package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/kardianos/service"
)

type connectorProgram struct {
	logger       *slog.Logger
	cloudBaseURL string
	tallyURL     string
	token        string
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
	client := &http.Client{Timeout: 15 * time.Second}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	p.logger.Info("tally connector started", slog.String("tally_url", p.tallyURL))
	for {
		select {
		case <-ctx.Done():
			p.logger.Info("tally connector stopping")
			return
		case <-ticker.C:
			p.sendHeartbeat(ctx, client)
		}
	}
}

func (p *connectorProgram) sendHeartbeat(ctx context.Context, client *http.Client) {
	if p.cloudBaseURL == "" || p.token == "" {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cloudBaseURL+"/api/v1/connector/heartbeat", nil)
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

func main() {
	svcFlag := flag.String("service", "", "Windows service control: install, uninstall, start, stop")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	prg := &connectorProgram{
		logger:       logger,
		cloudBaseURL: os.Getenv("CLOUD_API_BASE_URL"),
		tallyURL:     envOrDefault("TALLY_DEFAULT_URL", "http://127.0.0.1:9000"),
		token:        os.Getenv("CONNECTOR_TOKEN"),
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
