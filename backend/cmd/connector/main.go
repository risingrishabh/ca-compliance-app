package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kardianos/service"
)

type connectorJob struct {
	ID         string `json:"id"`
	JobType    string `json:"job_type"`
	RequestXML string `json:"request_xml"`
}

type connectorProgram struct {
	logger       *slog.Logger
	cloudBaseURL string
	tallyURL     string
	token        string
	pollInterval time.Duration
	cancel       context.CancelFunc
}

func (p *connectorProgram) Start(_ service.Service) error {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	go p.run(ctx)
	return nil
}

func (p *connectorProgram) Stop(_ service.Service) error {
	if p.cancel != nil {
		p.cancel()
	}
	return nil
}

func (p *connectorProgram) run(ctx context.Context) {
	client := &http.Client{Timeout: 30 * time.Second}
	hbTicker := time.NewTicker(30 * time.Second)
	defer hbTicker.Stop()

	pollInterval := p.pollInterval
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	jobTicker := time.NewTicker(pollInterval)
	defer jobTicker.Stop()

	p.logger.Info("tally connector started",
		slog.String("tally_url", p.tallyURL),
		slog.String("cloud_url", p.cloudBaseURL),
	)
	p.sendHeartbeat(ctx, client)

	for {
		select {
		case <-ctx.Done():
			p.logger.Info("tally connector stopping")
			return
		case <-hbTicker.C:
			p.sendHeartbeat(ctx, client)
		case <-jobTicker.C:
			p.pollAndExecuteOnce(ctx, client)
		}
	}
}

func (p *connectorProgram) sendHeartbeat(ctx context.Context, client *http.Client) {
	if p.cloudBaseURL == "" || p.token == "" {
		return
	}
	base := strings.TrimRight(p.cloudBaseURL, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/connector/heartbeat", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := client.Do(req)
	if err != nil {
		p.logger.Warn("connector heartbeat unreachable", slog.String("error", err.Error()))
		return
	}
	_ = resp.Body.Close()
}

// pollAndExecuteOnce leases one queued Tally job from the cloud server, forwards its XML to local
// TallyPrime (:9000), and submits the raw XML response or error back over HTTPS.
func (p *connectorProgram) pollAndExecuteOnce(ctx context.Context, client *http.Client) bool {
	if p.cloudBaseURL == "" || p.token == "" {
		return false
	}
	base := strings.TrimRight(p.cloudBaseURL, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/connector/jobs/next", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	resp, err := client.Do(req)
	if err != nil {
		p.logger.Warn("connector job poll failed", slog.String("error", err.Error()))
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		return false
	}
	if resp.StatusCode != http.StatusOK {
		p.logger.Warn("connector job poll unexpected status", slog.Int("status", resp.StatusCode))
		return false
	}

	var job connectorJob
	if err := json.NewDecoder(resp.Body).Decode(&job); err != nil {
		p.logger.Error("decode connector job failed", slog.String("error", err.Error()))
		return false
	}

	p.logger.Info("executing tally job", slog.String("job_id", job.ID), slog.String("job_type", job.JobType))

	var responseXML, errMsg string
	tReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tallyURL, strings.NewReader(job.RequestXML))
	if err != nil {
		errMsg = fmt.Sprintf("build local tally request: %v", err)
	} else {
		tReq.Header.Set("Content-Type", "application/xml; charset=utf-8")
		tResp, err := client.Do(tReq)
		if err != nil {
			errMsg = fmt.Sprintf("local tally unreachable at %s: %v", p.tallyURL, err)
		} else {
			raw, readErr := io.ReadAll(io.LimitReader(tResp.Body, 64<<20))
			_ = tResp.Body.Close()
			if readErr != nil {
				errMsg = fmt.Sprintf("read tally response: %v", readErr)
			} else if tResp.StatusCode < 200 || tResp.StatusCode >= 300 {
				errMsg = fmt.Sprintf("local tally returned http %d", tResp.StatusCode)
				responseXML = string(raw)
			} else {
				responseXML = string(raw)
			}
		}
	}

	resultPayload, _ := json.Marshal(map[string]string{
		"response_xml":  responseXML,
		"error_message": errMsg,
	})
	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/connector/jobs/"+job.ID+"/result", bytes.NewReader(resultPayload))
	if err != nil {
		return true
	}
	postReq.Header.Set("Authorization", "Bearer "+p.token)
	postReq.Header.Set("Content-Type", "application/json")
	postResp, err := client.Do(postReq)
	if err != nil {
		p.logger.Error("submit connector job result failed", slog.String("job_id", job.ID), slog.String("error", err.Error()))
		return true
	}
	_ = postResp.Body.Close()
	p.logger.Info("submitted tally job result", slog.String("job_id", job.ID), slog.Bool("has_error", errMsg != ""))
	return true
}

func main() {
	svcFlag := flag.String("service", "", "Windows service control: install, uninstall, start, stop")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	prg := &connectorProgram{
		logger:       logger,
		cloudBaseURL: os.Getenv("CLOUD_API_BASE_URL"),
		tallyURL:     envOrDefault("TALLY_DEFAULT_URL", "http://127.0.0.1:9000"),
		token:        os.Getenv("CONNECTOR_TOKEN"),
		pollInterval: 2 * time.Second,
	}

	svcConfig := &service.Config{
		Name:        "CAComplianceTallyConnector",
		DisplayName: "CA Compliance Tally Connector",
		Description: "Relays local TallyPrime XML/JSON sync and CA-approved pushes over HTTPS in Web mode.",
	}
	s, err := service.New(prg, svcConfig)
	if err != nil {
		logger.Error("init service failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
	if *svcFlag != "" {
		if err := service.Control(s, *svcFlag); err != nil {
			logger.Error("service control failed", slog.String("action", *svcFlag), slog.String("error", err.Error()))
			os.Exit(1)
		}
		return
	}
	if err := s.Run(); err != nil {
		logger.Error("connector exited with error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
