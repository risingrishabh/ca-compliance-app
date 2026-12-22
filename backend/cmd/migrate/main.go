package main

import (
	"context"
	"fmt"
	"os"

	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "db connect error: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.MigrateUp(ctx, pool); err != nil {
		fmt.Fprintf(os.Stderr, "migrate up error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Migrations (goose + river) applied successfully.")
}
