package health

import (
	"context"
	"path/filepath"
	"testing"

	"docompose/internal/store"
)

type fakeSource struct{ cs []Container }

func (f fakeSource) Containers(ctx context.Context) ([]Container, error) { return f.cs, nil }

func TestScanMarksDegradedAndRecovers(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	stack, err := st.CreateStack(ctx, "demo", t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	w := &Watcher{Store: st, Source: fakeSource{cs: []Container{{ID: "c1", Project: "demo", Service: "web", Health: "unhealthy"}}}}
	w.scan(ctx)
	got, _ := st.GetStack(ctx, stack.ID)
	if got.Status != "degraded" {
		t.Fatalf("status = %s", got.Status)
	}
	w.Source = fakeSource{cs: []Container{{ID: "c1", Project: "demo", Service: "web", Health: "healthy"}}}
	w.scan(ctx)
	got, _ = st.GetStack(ctx, stack.ID)
	if got.Status != "healthy" {
		t.Fatalf("status = %s", got.Status)
	}
}
