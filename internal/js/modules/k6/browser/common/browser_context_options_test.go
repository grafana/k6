package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeolocationValidate(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		location Geolocation
		wantErr  string
	}{
		{"zero values", Geolocation{}, ""},
		{"fractional values", Geolocation{Longitude: -73.5, Latitude: 40.75, Accuracy: 0.5}, ""},
		{"minimum longitude", Geolocation{Longitude: -180}, ""},
		{"maximum longitude", Geolocation{Longitude: 180}, ""},
		{"minimum latitude", Geolocation{Latitude: -90}, ""},
		{"maximum latitude", Geolocation{Latitude: 90}, ""},
		{"below minimum longitude", Geolocation{Longitude: -180.01}, "invalid longitude"},
		{"above maximum longitude", Geolocation{Longitude: 180.01}, "invalid longitude"},
		{"below minimum latitude", Geolocation{Latitude: -90.01}, "invalid latitude"},
		{"above maximum latitude", Geolocation{Latitude: 90.01}, "invalid latitude"},
		{"negative accuracy", Geolocation{Accuracy: -0.01}, "invalid accuracy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.location.Validate()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}
