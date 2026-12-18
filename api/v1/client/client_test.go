package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "go.k6.io/k6/v2/api/v1"
)

func TestCallAPIErrorResponses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		checkErr   func(t *testing.T, err error)
	}{
		{
			name:       "valid k6 API error",
			statusCode: http.StatusInternalServerError,
			body:       `{"errors":[{"status":"500","title":"Pause error","detail":"test execution wasn't paused"}]}`,
			checkErr: func(t *testing.T, err error) {
				t.Helper()
				var apiErr v1.Error
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, "500", apiErr.Status)
				assert.Equal(t, "Pause error", apiErr.Title)
				assert.Equal(t, "test execution wasn't paused", apiErr.Detail)
			},
		},
		{
			name:       "empty JSON object",
			statusCode: http.StatusServiceUnavailable,
			body:       `{}`,
			checkErr: func(t *testing.T, err error) {
				t.Helper()
				var apiErr v1.Error
				assert.NotErrorAs(t, err, &apiErr)
				assert.Contains(t, err.Error(), "503")
				assert.Contains(t, err.Error(), "{}")
			},
		},
		{
			name:       "empty errors array",
			statusCode: http.StatusBadGateway,
			body:       `{"errors":[]}`,
			checkErr: func(t *testing.T, err error) {
				t.Helper()
				var apiErr v1.Error
				assert.NotErrorAs(t, err, &apiErr)
				assert.Contains(t, err.Error(), "502")
			},
		},
		{
			name:       "non-k6 JSON error",
			statusCode: http.StatusServiceUnavailable,
			body:       `{"error":"no healthy upstream"}`,
			checkErr: func(t *testing.T, err error) {
				t.Helper()
				var apiErr v1.Error
				assert.NotErrorAs(t, err, &apiErr)
				assert.Contains(t, err.Error(), "503")
				assert.Contains(t, err.Error(), "no healthy upstream")
			},
		},
		{
			name:       "plain text error",
			statusCode: http.StatusServiceUnavailable,
			body:       `no healthy upstream`,
			checkErr: func(t *testing.T, err error) {
				t.Helper()
				var apiErr v1.Error
				assert.NotErrorAs(t, err, &apiErr)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(srv.Close)

			c, err := New(strings.TrimPrefix(srv.URL, "http://"), WithHTTPClient(srv.Client()))
			require.NoError(t, err)

			err = c.CallAPI(context.Background(), http.MethodGet, &url.URL{Path: "/v1/status"}, nil, nil)
			require.Error(t, err)
			tt.checkErr(t, err)
		})
	}
}
