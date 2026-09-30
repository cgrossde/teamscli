package browser

import "testing"

func TestRemoteDebuggingPort(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    string
	}{
		{name: "explicit port", command: "chrome --user-data-dir=/tmp/profile --remote-debugging-port=64151", want: "64151"},
		{name: "followed by flag", command: "chrome --remote-debugging-port=9223 --headless", want: "9223"},
		{name: "missing", command: "chrome --headless", want: ""},
		{name: "automatic port", command: "chrome --remote-debugging-port=0", want: ""},
		{name: "invalid", command: "chrome --remote-debugging-port=70000", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := remoteDebuggingPort(tt.command); got != tt.want {
				t.Errorf("remoteDebuggingPort() = %q, want %q", got, tt.want)
			}
		})
	}
}
