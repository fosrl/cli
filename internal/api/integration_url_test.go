package api

import "testing"

func TestIntegrationAPIBaseURL(t *testing.T) {
	tests := []struct {
		endpoint string
		want     string
	}{
		{"https://pangolin.example.com/api/v1/integration", "https://pangolin.example.com/api/v1/integration"},
		{"https://pangolin.example.com/api/v1/integration/", "https://pangolin.example.com/api/v1/integration"},
		{"pangolin.example.com/api/v1/integration", "https://pangolin.example.com/api/v1/integration"},
		{"https://api.pangolin.net/v1", "https://api.pangolin.net/v1"},
		{"https://api.pangolin.net", "https://api.pangolin.net/v1"},
		{"https://api.example.com/", "https://api.example.com/v1"},
		{"api.example.com", "https://api.example.com/v1"},
		{"http://localhost:3003", "http://localhost:3003/v1"},
	}
	for _, tt := range tests {
		if got := IntegrationAPIBaseURL(tt.endpoint); got != tt.want {
			t.Errorf("IntegrationAPIBaseURL(%q) = %q, want %q", tt.endpoint, got, tt.want)
		}
	}
}
