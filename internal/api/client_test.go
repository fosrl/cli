package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

const nginx502Page = "<html>\r\n<head><title>502 Bad Gateway</title></head>\r\n<body>\r\n" +
	"<center><h1>502 Bad Gateway</h1></center>\r\n<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n"

func newReplyServer(t *testing.T, status int, contentType, body string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)

	client, err := NewClient(ClientConfig{BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

// A reply that isn't the API's JSON, such as a reverse proxy's 404 or 502
// page, must name the HTTP status and show the start of the body rather than
// a JSON syntax error.
func TestRequestNonJSONReplyNamesStatusAndBody(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		want        string
	}{
		{
			name:        "proxy 404 in plain text",
			status:      http.StatusNotFound,
			contentType: "text/plain; charset=utf-8",
			body:        "404 page not found\n",
			want:        "HTTP 404 Not Found, response is not JSON: 404 page not found",
		},
		{
			name:        "proxy 502 HTML page, cut to 100 characters",
			status:      http.StatusBadGateway,
			contentType: "text/html",
			body:        nginx502Page,
			want: "HTTP 502 Bad Gateway, response is not JSON: " +
				"<html> <head><title>502 Bad Gateway</title></head> <body> <center><h1>502 Bad Gateway</h1></center>...",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := newReplyServer(t, tc.status, tc.contentType, tc.body)

			err := client.Get("/user", nil)
			if err == nil {
				t.Fatal("Get returned no error")
			}
			if got := err.Error(); got != tc.want {
				t.Errorf("error = %q\nwant    %q", got, tc.want)
			}
		})
	}
}

// The device login calls parse replies on their own path; it must report a
// non-JSON reply the same way.
func TestStartDeviceWebAuthNonJSONReplyNamesStatusAndBody(t *testing.T) {
	client := newReplyServer(t, http.StatusNotFound, "text/plain; charset=utf-8", "404 page not found\n")

	_, err := StartDeviceWebAuth(client, DeviceWebAuthStartRequest{})
	if err == nil {
		t.Fatal("StartDeviceWebAuth returned no error")
	}
	want := "HTTP 404 Not Found, response is not JSON: 404 page not found"
	if got := err.Error(); got != want {
		t.Errorf("error = %q\nwant    %q", got, want)
	}
}

// A JSON error reply keeps its message.
func TestRequestJSONErrorReplyKeepsItsMessage(t *testing.T) {
	client := newReplyServer(t, http.StatusNotFound, "application/json",
		`{"data":null,"success":false,"error":true,"message":"Resource not found","status":404}`)

	err := client.Get("/resource/abc", nil)
	if err == nil {
		t.Fatal("Get returned no error")
	}
	if got, want := err.Error(), "Resource not found"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

// A reverse proxy or firewall can answer an error status with no body at all.
// That must not pass as a successful call.
func TestRequestEmptyErrorReplyIsAnError(t *testing.T) {
	client := newReplyServer(t, http.StatusBadGateway, "text/plain", "")

	_, err := client.ApplyBlueprint("my-org", "home", "public-resources: {}\n")
	if err == nil {
		t.Fatal("ApplyBlueprint returned no error for an empty 502")
	}
	if got, want := err.Error(), "HTTP 502 Bad Gateway, response is not JSON"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

// An empty reply with a success status stays a success.
func TestRequestEmptySuccessReply(t *testing.T) {
	client := newReplyServer(t, http.StatusNoContent, "text/plain", "")

	if err := client.Delete("/resource/abc", nil); err != nil {
		t.Errorf("Delete returned %v for an empty 204", err)
	}
}
