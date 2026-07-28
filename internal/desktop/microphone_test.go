package desktop

import (
	"errors"
	"strings"
	"testing"
)

func TestMicrophonePermissionsRequestAccess(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		granted bool
	}{
		{name: "granted", granted: true},
		{name: "denied", granted: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			permissions := NewMicrophonePermissions()
			permissions.requestAccess = func() (bool, error) {
				return test.granted, nil
			}

			granted, err := permissions.RequestAccess()
			if err != nil {
				t.Fatal(err)
			}
			if granted != test.granted {
				t.Fatalf("RequestAccess() = %t, want %t", granted, test.granted)
			}
		})
	}
}

func TestMicrophonePermissionsRequestAccessError(t *testing.T) {
	t.Parallel()
	permissions := NewMicrophonePermissions()
	permissions.requestAccess = func() (bool, error) {
		return false, errors.New("native failure")
	}

	granted, err := permissions.RequestAccess()
	if granted {
		t.Fatal("RequestAccess() = true after an error")
	}
	if err == nil || !strings.Contains(err.Error(), "native failure") {
		t.Fatalf("RequestAccess() error = %v", err)
	}
}
