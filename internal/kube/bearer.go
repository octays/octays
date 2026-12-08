package kube

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"k8s.io/client-go/rest"
)

// BearerConfig is the persistable part of a token connection. Inline tokens
// are supplied by the credential vault when an operation starts.
type BearerConfig struct {
	Server    string `json:"server"`
	CAFile    string `json:"ca_file,omitempty"`
	TokenFile string `json:"token_file,omitempty"`
}

func (b BearerConfig) ValidServer() bool {
	u, err := url.Parse(b.Server)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func (b BearerConfig) Connect(token string) (*Client, error) {
	if !b.ValidServer() {
		return nil, errors.New("expected an HTTPS Kubernetes API server URL without credentials, query or fragment")
	}
	token = strings.TrimSpace(token)
	if (token == "") == (b.TokenFile == "") || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("provide a single bearer token or a token file")
	}
	server, _ := url.Parse(b.Server)
	return newClient(&rest.Config{
		Host: b.Server, BearerToken: token, BearerTokenFile: b.TokenFile,
		TLSClientConfig: rest.TLSClientConfig{CAFile: b.CAFile},
		WrapTransport: func(next http.RoundTripper) http.RoundTripper {
			return bearerTransport{host: server.Host, next: next}
		},
	})
}

// client-go adds the token at the transport layer for every request, including
// redirects followed by net/http. Bind it to the configured API server.
type bearerTransport struct {
	host string
	next http.RoundTripper
}

func (t bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || !strings.EqualFold(r.URL.Host, t.host) {
		return nil, errors.New("refusing to send a Kubernetes token to another origin")
	}
	return t.next.RoundTrip(r)
}
func (t bearerTransport) WrappedRoundTripper() http.RoundTripper { return t.next }
