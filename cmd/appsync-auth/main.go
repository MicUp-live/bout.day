// Command appsync-auth is the AppSync Events AWS_LAMBDA authorizer. It verifies JamLine role tokens with the signing
// key alone (no database), so connect and subscribe stay fast and the function needs no DSQL access.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"jamline/internal/awsapi"
	"jamline/internal/lambdart"
	"jamline/internal/logging"
	"jamline/internal/service"
)

func main() {
	logging.Setup()
	ctx := context.Background()
	aws := awsapi.New(os.Getenv("AWS_REGION"), awsapi.EnvCredentials)
	key, err := param(ctx, aws, "TOKEN_KEY_PARAM")
	if err == nil && (len(key) < 32 || strings.HasPrefix(key, "PLACEHOLDER")) {
		err = fmt.Errorf("token key is missing or still the OpenTofu placeholder")
	}
	var prev [][]byte
	if p, prevErr := param(ctx, aws, "PREVIOUS_TOKEN_KEY_PARAM"); prevErr != nil {
		slog.WarnContext(ctx, "failed to load previous token key", "error", prevErr)
	} else if len(p) >= 32 {
		prev = append(prev, []byte(p))
	}
	var auth *service.RealtimeAuthorizer
	if err == nil {
		auth, err = service.NewRealtimeAuthorizer([]byte(key), prev...)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "appsync-auth:", err)
		os.Exit(1)
	}
	lambdart.Start(func(_ context.Context, raw json.RawMessage) (any, error) { return auth.HandleEvent(raw), nil })
}

func param(ctx context.Context, aws *awsapi.Client, env string) (string, error) {
	name := os.Getenv(env)
	if name == "" {
		return "", nil
	}
	return aws.Parameter(ctx, name)
}
