// Command api serves the JamLine HTTP API: inside AWS Lambda behind API Gateway, or locally (go run ./cmd/api) on
// JAMLINE_LISTEN against PostgreSQL with the built SPA from web/dist.
package main

import (
	"context"
	"fmt"
	"os"

	"jamline/internal/lambdart"
	"jamline/internal/logging"
	"jamline/internal/service"
	"jamline/internal/statsbook"
	"jamline/internal/wiring"
)

func main() {
	logging.Setup()
	ctx := context.Background()
	env, err := wiring.Load(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
	env.Handler.ValidateStatsbookTemplate = statsbook.ValidateTemplate
	if !wiring.InLambda() {
		if err := serveLocal(ctx, env); err != nil {
			fmt.Fprintln(os.Stderr, "api:", err)
			os.Exit(1)
		}
		return
	}
	svc, err := service.New(env.Config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
	lambdart.Start(lambdart.HTTPAPI(service.NewHandler(svc, env.Handler)))
}
