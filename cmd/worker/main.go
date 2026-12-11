// Command worker is the StatsBook SQS consumer: each message names a finalized bout whose .xlsx it writes to the
// private StatsBook bucket.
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
	if err == nil && env.AWS == nil {
		err = fmt.Errorf("AWS_REGION is required")
	}
	var svc *service.Service
	if err == nil {
		svc, err = service.New(env.Config)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
	w := &statsbook.Worker{Service: svc, Objects: env.AWS, Bucket: os.Getenv("STATSBOOK_BUCKET")}
	lambdart.Start(w.HandleSQS)
}
