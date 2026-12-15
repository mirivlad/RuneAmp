package main

import (
	"context"
	"io"
	"time"
)

// Progress belongs to this operation's context, never ordinary track lookups.
// Callbacks run outside database transactions.
type catalogProgressKey struct{}
type catalogProgressSink func(func(*rightsCatalogJob))

func (a *App) withCatalogProgress(ctx context.Context) context.Context {
	return context.WithValue(ctx, catalogProgressKey{}, catalogProgressSink(func(update func(*rightsCatalogJob)) {
		a.rightsCatalogMu.Lock()
		defer a.rightsCatalogMu.Unlock()
		update(&a.rightsCatalogJob)
		a.rightsCatalogJob.Updated = time.Now().Unix()
	}))
}
func catalogProgress(ctx context.Context, update func(*rightsCatalogJob)) {
	if f, ok := ctx.Value(catalogProgressKey{}).(catalogProgressSink); ok {
		f(update)
	}
}
func catalogParsed(ctx context.Context, n int) {
	catalogProgress(ctx, func(j *rightsCatalogJob) { j.Phase = "parsing"; j.Processed = n })
}

type catalogDownloadReader struct {
	ctx             context.Context
	r               io.Reader
	total, received int64
	start, last     time.Time
}

func (r *catalogDownloadReader) report() {
	now := time.Now()
	seconds := now.Sub(r.start).Seconds()
	var speed int64
	if seconds > 0 {
		speed = int64(float64(r.received) / seconds)
	}
	catalogProgress(r.ctx, func(j *rightsCatalogJob) { j.Bytes = r.received; j.TotalBytes = r.total; j.BytesPerSecond = speed })
	r.last = now
}
func (r *catalogDownloadReader) Read(b []byte) (int, error) {
	n, e := r.r.Read(b)
	r.received += int64(n)
	if e != nil || time.Since(r.last) >= 200*time.Millisecond {
		r.report()
	}
	return n, e
}
func catalogDownloadBody(ctx context.Context, r io.Reader, total int64) io.Reader {
	if _, ok := ctx.Value(catalogProgressKey{}).(catalogProgressSink); !ok {
		return r
	}
	p := &catalogDownloadReader{ctx: ctx, r: r, total: max(0, total), start: time.Now()}
	p.report()
	return p
}
