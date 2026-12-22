package tally

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Transport abstracts Offline LAN direct HTTP calls to TallyPrime (:9000) vs Web-mode connector relay.
type Transport interface {
	SendXML(ctx context.Context, hostURL string, reqXML []byte) (int, []byte, error)
}

// DirectHTTPTransport talks directly to TallyPrime's built-in HTTP XML server on localhost or office LAN.
type DirectHTTPTransport struct {
	Client *http.Client
}

func NewDirectHTTPTransport() *DirectHTTPTransport {
	return &DirectHTTPTransport{
		Client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (t *DirectHTTPTransport) SendXML(ctx context.Context, hostURL string, reqXML []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hostURL, bytes.NewReader(reqXML))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")

	res, err := t.Client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("tally http request failed: %w", err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return res.StatusCode, nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return res.StatusCode, body, fmt.Errorf("tally returned http %d", res.StatusCode)
	}
	return res.StatusCode, body, nil
}
