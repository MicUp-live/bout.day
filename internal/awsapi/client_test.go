package awsapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestClientConcurrentSigningAndBodyDrain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case http.MethodDelete:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("deleted"))
		case http.MethodGet:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("payload"))
		default:
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	creds := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "AKIA", SecretAccessKey: "SECRET"}, nil
	})
	client := New("us-east-2", creds)
	client.Endpoint = srv.URL
	client.HTTP = srv.Client()

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers*4)
	ctx := context.Background()

	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := fmt.Sprintf("k-%d", id)
			if err := client.PutObject(ctx, "bucket", key, "text/plain", []byte("hello")); err != nil {
				errs <- err
				return
			}
			if _, err := client.GetObject(ctx, "bucket", key, 1024); err != nil {
				errs <- err
				return
			}
			if _, err := client.PresignGet(ctx, "bucket", key, "file.txt", time.Minute); err != nil {
				errs <- err
				return
			}
			if err := client.DeleteObject(ctx, "bucket", key); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent awsapi call failed: %v", err)
	}
}
