package tally

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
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

// ConnectorRelayTransport queues Tally XML requests into tally_connector_jobs for the Windows
// Tally Connector service to lease over HTTPS, execute locally against TallyPrime :9000, and return.
type ConnectorRelayTransport struct {
	Pool         *pgxpool.Pool
	PollInterval time.Duration
	WaitTimeout  time.Duration
}

func NewConnectorRelayTransport(pool *pgxpool.Pool) *ConnectorRelayTransport {
	return &ConnectorRelayTransport{
		Pool:         pool,
		PollInterval: 50 * time.Millisecond,
		WaitTimeout:  45 * time.Second,
	}
}

// ConnectorTargetURI encodes companyID and jobType into a transport target URI.
func ConnectorTargetURI(companyID uuid.UUID, jobType string) string {
	return fmt.Sprintf("connector://%s/%s", companyID.String(), jobType)
}

func (t *ConnectorRelayTransport) SendXML(ctx context.Context, targetURI string, reqXML []byte) (int, []byte, error) {
	if t.Pool == nil {
		return 0, nil, errors.New("connector relay requires database pool")
	}
	trimmed := strings.TrimPrefix(targetURI, "connector://")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) != 2 {
		return 0, nil, fmt.Errorf("invalid connector URI %q", targetURI)
	}
	companyID, err := uuid.Parse(parts[0])
	if err != nil {
		return 0, nil, fmt.Errorf("invalid company id in connector URI: %w", err)
	}
	jobType := parts[1]

	var jobID uuid.UUID
	if err := t.Pool.QueryRow(ctx, `
		INSERT INTO tally_connector_jobs (company_id, job_type, request_xml, status)
		VALUES ($1, $2, $3, 'queued')
		RETURNING id
	`, companyID, jobType, string(reqXML)).Scan(&jobID); err != nil {
		return 0, nil, fmt.Errorf("enqueue connector job: %w", err)
	}

	waitTimeout := t.WaitTimeout
	if waitTimeout <= 0 {
		waitTimeout = 45 * time.Second
	}
	pollInterval := t.PollInterval
	if pollInterval <= 0 {
		pollInterval = 50 * time.Millisecond
	}

	waitCtx, cancel := context.WithTimeout(ctx, waitTimeout)
	defer cancel()

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			_, _ = t.Pool.Exec(context.Background(), `
				UPDATE tally_connector_jobs
				SET status = 'failed', error_message = 'timed out waiting for Windows Tally Connector', completed_at = NOW()
				WHERE id = $1 AND status IN ('queued', 'leased')
			`, jobID)
			return http.StatusGatewayTimeout, nil, fmt.Errorf("connector job %s timed out waiting for Windows Tally Connector", jobID)
		case <-ticker.C:
			var status, respXML, errMsg string
			err := t.Pool.QueryRow(waitCtx, `
				SELECT status, COALESCE(response_xml,''), COALESCE(error_message,'')
				FROM tally_connector_jobs
				WHERE id = $1
			`, jobID).Scan(&status, &respXML, &errMsg)
			if err != nil {
				return 0, nil, err
			}
			switch status {
			case "completed":
				return http.StatusOK, []byte(respXML), nil
			case "failed":
				if errMsg == "" {
					errMsg = "connector reported failure"
				}
				return http.StatusBadGateway, []byte(respXML), errors.New(errMsg)
			}
		}
	}
}

// RouterTransport dispatches connector:// URIs to ConnectorRelayTransport and HTTP URLs to DirectHTTPTransport.
type RouterTransport struct {
	Direct Transport
	Relay  Transport
}

func NewRouterTransport(pool *pgxpool.Pool, direct Transport) *RouterTransport {
	if direct == nil {
		direct = NewDirectHTTPTransport()
	}
	return &RouterTransport{
		Direct: direct,
		Relay:  NewConnectorRelayTransport(pool),
	}
}

func (r *RouterTransport) SendXML(ctx context.Context, hostURL string, reqXML []byte) (int, []byte, error) {
	if strings.HasPrefix(hostURL, "connector://") && r.Relay != nil {
		return r.Relay.SendXML(ctx, hostURL, reqXML)
	}
	return r.Direct.SendXML(ctx, hostURL, reqXML)
}
