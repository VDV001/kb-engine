package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/daniil/kb-engine/internal/usecase/chat"
)

// Measurement captures one comparison call without exposing HTTP error bodies.
type Measurement struct {
	Reply chat.ModelReply
	Code  int
	First *time.Duration
	Total time.Duration
}

type measuredTransport struct {
	next http.RoundTripper
	code *int
}

func (t measuredTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	// A missing GetBody also prevents the HTTP transport from replaying this POST.
	req := r.Clone(r.Context())
	req.GetBody = nil
	res, err := t.next.RoundTrip(req)
	if res != nil {
		*t.code = res.StatusCode
	}
	return res, err
}

// Compare sends a single isolated request. Stream capability discovery and redirects
// cannot trigger a second POST.
func (c Client) Compare(ctx context.Context, msg []chat.ModelMessage, stream bool) (Measurement, error) {
	var m Measurement
	hc := http.DefaultClient
	if c.HTTP != nil {
		hc = c.HTTP
	}
	transport := hc.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	c.HTTP = &http.Client{Transport: measuredTransport{next: transport, code: &m.Code},
		Timeout: hc.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r := c.request(msg, nil)
	r.Stream = stream
	if stream {
		r.StreamOptions = &wireStreamOptions{IncludeUsage: true}
	}
	start := time.Now()
	res, err := c.send(ctx, r)
	if err != nil {
		m.Reply = c.accountingReply(err, msg)
	} else {
		defer func() { _ = res.Body.Close() }()
		m.Reply, m.First, err = c.readMeasurement(res, stream, start)
		c.sanitizeAccounting(&m.Reply, msg)
	}
	m.Total = time.Since(start)
	return m, err
}

func (c Client) readMeasurement(res *http.Response, stream bool, start time.Time) (chat.ModelReply, *time.Duration, error) {
	if !stream || strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		body, err := io.ReadAll(io.LimitReader(res.Body, maxReply))
		if err != nil {
			return chat.ModelReply{}, nil, ErrServer
		}
		reply, err := c.parse(body)
		return reply, nil, err
	}
	var first *time.Duration
	var partial string
	reply, err := c.readStream(io.LimitReader(res.Body, maxReply), func(text string) {
		if first == nil && text != "" {
			first = new(time.Since(start))
		}
		partial = text
	})
	if err != nil && !errors.Is(err, ErrProviderRoute) {
		reply.Content = partial
	}
	return reply, first, err
}
