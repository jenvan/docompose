package logs

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/docker/docker/pkg/stdcopy"
)

type fakeSource struct {
	body []byte
}

func (f *fakeSource) Containers(ctx context.Context, project string) ([]Container, error) {
	return []Container{{ID: "abc", Name: "demo-web-1", Service: "web"}}, nil
}
func (f *fakeSource) Logs(ctx context.Context, container, tail string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.body)), nil
}

func TestStreamMergesLinesAndSSE(t *testing.T) {
	var buf bytes.Buffer
	out := stdcopy.NewStdWriter(&buf, stdcopy.Stdout)
	errOut := stdcopy.NewStdWriter(&buf, stdcopy.Stderr)
	_, _ = out.Write([]byte("hello\nworld\n"))
	_, _ = errOut.Write([]byte("boom\n"))
	hub := NewHub(&fakeSource{body: buf.Bytes()}, nil)
	s, err := hub.Get(context.Background(), "demo", "10")
	if err != nil {
		t.Fatal(err)
	}
	history, ch, unsub := s.Subscribe(0)
	defer unsub()
	if len(history) != 0 {
		t.Fatalf("history = %+v", history)
	}
	deadline := time.After(2 * time.Second)
	var lines []Line
	for len(lines) < 3 {
		select {
		case l := <-ch:
			lines = append(lines, l)
		case <-deadline:
			t.Fatalf("timed out, got %+v", lines)
		}
	}
	if lines[0].Text != "hello" || lines[1].Text != "world" || lines[2].Stream != "stderr" {
		t.Fatalf("lines = %+v", lines)
	}
	var sse bytes.Buffer
	if err := SSE(&sse, lines[0]); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(sse.Bytes(), []byte("event: log")) || !bytes.Contains(sse.Bytes(), []byte(`"seq":1`)) {
		t.Fatalf("sse = %s", sse.String())
	}
	hub.Release("demo", s)
}
