package logs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
)

type Line struct {
	Seq       int64     `json:"seq"`
	Container string    `json:"container"`
	Service   string    `json:"service"`
	Stream    string    `json:"stream"`
	Text      string    `json:"text"`
	At        time.Time `json:"at"`
	Gap       bool      `json:"gap,omitempty"`
}

type Container struct {
	ID      string
	Name    string
	Service string
}

type Source interface {
	Containers(ctx context.Context, project string) ([]Container, error)
	Logs(ctx context.Context, container string, tail string) (io.ReadCloser, error)
}

type DockerSource struct {
	Client client.APIClient
}

func (d *DockerSource) Containers(ctx context.Context, project string) ([]Container, error) {
	list, err := d.Client.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project="+project)),
	})
	if err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(list))
	for _, c := range list {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		out = append(out, Container{ID: c.ID, Name: name, Service: c.Labels["com.docker.compose.service"]})
	}
	return out, nil
}

func (d *DockerSource) Logs(ctx context.Context, containerID, tail string) (io.ReadCloser, error) {
	if tail == "" {
		tail = "200"
	}
	return d.Client.ContainerLogs(ctx, containerID, container.LogsOptions{
		ShowStdout: true, ShowStderr: true, Follow: true, Tail: tail, Timestamps: true,
	})
}

type Hub struct {
	Source Source
	Logger *slog.Logger
	mu     sync.Mutex
	stream map[string]*Stream
}

func NewHub(source Source, logger *slog.Logger) *Hub {
	return &Hub{Source: source, Logger: logger, stream: map[string]*Stream{}}
}

func (h *Hub) Get(ctx context.Context, project, tail string) (*Stream, error) {
	if h.Source == nil {
		return nil, errors.New("log source unavailable")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.stream[project]; ok {
		return s, nil
	}
	s := newStream(h.Source, project, tail, h.Logger)
	h.stream[project] = s
	s.start(context.Background())
	return s, nil
}

func (h *Hub) Release(project string, s *Stream) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stream[project] == s && s.subscriberCount() == 0 {
		s.Close()
		delete(h.stream, project)
	}
}

type Stream struct {
	source  Source
	project string
	tail    string
	logger  *slog.Logger
	mu      sync.Mutex
	lines   []Line
	nextSeq int64
	subs    map[chan Line]struct{}
	closed  bool
	cancel  context.CancelFunc
}

func newStream(source Source, project, tail string, logger *slog.Logger) *Stream {
	return &Stream{source: source, project: project, tail: tail, logger: logger, subs: map[chan Line]struct{}{}}
}

func (s *Stream) start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	go func() {
		containers, err := s.source.Containers(ctx, s.project)
		if err != nil {
			s.publish(Line{Text: "读取容器日志失败: " + err.Error(), Stream: "stderr"})
			return
		}
		if len(containers) == 0 {
			s.publish(Line{Text: "没有运行中的容器", Stream: "stderr"})
			return
		}
		var wg sync.WaitGroup
		for _, c := range containers {
			wg.Add(1)
			go func(c Container) {
				defer wg.Done()
				s.follow(ctx, c)
			}(c)
		}
		wg.Wait()
	}()
}

func (s *Stream) follow(ctx context.Context, c Container) {
	rc, err := s.source.Logs(ctx, c.ID, s.tail)
	if err != nil {
		s.publish(Line{Container: c.Name, Service: c.Service, Stream: "stderr", Text: "打开日志失败: " + err.Error()})
		return
	}
	defer rc.Close()
	out := &lineSink{stream: s, container: c.Name, service: c.Service, kind: "stdout"}
	errOut := &lineSink{stream: s, container: c.Name, service: c.Service, kind: "stderr"}
	_, _ = stdcopy.StdCopy(out, errOut, rc)
	out.Flush()
	errOut.Flush()
}

func (s *Stream) publish(line Line) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.nextSeq++
	line.Seq = s.nextSeq
	if line.At.IsZero() {
		line.At = time.Now().UTC()
	}
	if len(s.lines) >= 1000 {
		s.lines = s.lines[1:]
	}
	s.lines = append(s.lines, line)
	for ch := range s.subs {
		select {
		case ch <- line:
		default:
			// Slow consumers are allowed to miss lines; the SSE sequence id still advances.
		}
	}
}

func (s *Stream) Subscribe(after int64) ([]Line, chan Line, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	history := []Line{}
	for _, l := range s.lines {
		if l.Seq > after {
			history = append(history, l)
		}
	}
	ch := make(chan Line, 128)
	s.subs[ch] = struct{}{}
	return history, ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

func (s *Stream) subscriberCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.subs)
}

func (s *Stream) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

type lineSink struct {
	stream    *Stream
	container string
	service   string
	kind      string
	mu        sync.Mutex
	buf       strings.Builder
}

func (w *lineSink) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			w.FlushLocked()
			continue
		}
		w.buf.WriteByte(b)
		if w.buf.Len() > 64*1024 {
			w.FlushLocked()
		}
	}
	return len(p), nil
}

func (w *lineSink) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.FlushLocked()
}

func (w *lineSink) FlushLocked() {
	if w.buf.Len() == 0 {
		return
	}
	text := w.buf.String()
	w.buf.Reset()
	w.stream.publish(Line{Container: w.container, Service: w.service, Stream: w.kind, Text: text})
}

func SSE(w io.Writer, line Line) error {
	b, err := json.Marshal(line)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: log\ndata: %s\n\n", line.Seq, b)
	return err
}
