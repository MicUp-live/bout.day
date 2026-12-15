package lambdart

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"unicode/utf8"
)

// HTTPAPIRequest is the API Gateway HTTP API payload format 2.0.
type HTTPAPIRequest struct {
	RawPath         string            `json:"rawPath"`
	RawQueryString  string            `json:"rawQueryString"`
	Cookies         []string          `json:"cookies"`
	Headers         map[string]string `json:"headers"`
	Body            string            `json:"body"`
	IsBase64Encoded bool              `json:"isBase64Encoded"`
	RequestContext  struct {
		DomainName string `json:"domainName"`
		HTTP       struct {
			Method   string `json:"method"`
			SourceIP string `json:"sourceIp"`
		} `json:"http"`
	} `json:"requestContext"`
}

type HTTPAPIResponse struct {
	StatusCode      int               `json:"statusCode"`
	Headers         map[string]string `json:"headers"`
	Cookies         []string          `json:"cookies,omitempty"`
	Body            string            `json:"body"`
	IsBase64Encoded bool              `json:"isBase64Encoded"`
}

// HTTPAPI adapts an http.Handler to HTTP API invocations, buffering the response because Lambda returns it whole.
func HTTPAPI(h http.Handler) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		req, err := decodeHTTPAPIRequest(ctx, raw)
		if err != nil {
			return nil, err
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return encodeHTTPAPIResponse(rec), nil
	}
}

func decodeHTTPAPIRequest(ctx context.Context, raw json.RawMessage) (*http.Request, error) {
	var ev HTTPAPIRequest
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, err
	}
	body := []byte(ev.Body)
	if ev.IsBase64Encoded {
		var err error
		if body, err = base64.StdEncoding.DecodeString(ev.Body); err != nil {
			return nil, err
		}
	}
	target := ev.RawPath
	if ev.RawQueryString != "" {
		target += "?" + ev.RawQueryString
	}
	req, err := http.NewRequestWithContext(ctx, ev.RequestContext.HTTP.Method, "https://"+ev.RequestContext.DomainName+target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range ev.Headers {
		req.Header.Set(k, v)
	}
	if len(ev.Cookies) > 0 {
		req.Header.Set("Cookie", strings.Join(ev.Cookies, "; "))
	}
	if ev.RequestContext.HTTP.SourceIP != "" {
		req.RemoteAddr = net.JoinHostPort(ev.RequestContext.HTTP.SourceIP, "0")
	}
	return req, nil
}

func encodeHTTPAPIResponse(rec *httptest.ResponseRecorder) HTTPAPIResponse {
	res := rec.Result()
	defer res.Body.Close()
	out := HTTPAPIResponse{StatusCode: res.StatusCode, Headers: map[string]string{}, Cookies: res.Header.Values("Set-Cookie")}
	for k, v := range res.Header {
		if k != "Set-Cookie" {
			out.Headers[k] = strings.Join(v, ", ")
		}
	}
	b := rec.Body.Bytes()
	if utf8.Valid(b) {
		out.Body = string(b)
	} else {
		out.Body, out.IsBase64Encoded = base64.StdEncoding.EncodeToString(b), true
	}
	return out
}
