package daemon

import (
	"testing"

	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/ipc"
	"github.com/KevinAdiwiguna/Kiara-Ai-Assistant/internal/memory"
)

func TestRequestToolOwner(t *testing.T) {
	cases := []struct {
		name    string
		source  string
		request ipc.ChatRequest
		want    bool
	}{
		{name: "cli source always owner", source: "cli", request: ipc.ChatRequest{IsOwner: false}, want: true},
		{name: "discord owner flag true", source: "discord", request: ipc.ChatRequest{IsOwner: true}, want: true},
		{name: "discord guest flag false", source: "discord", request: ipc.ChatRequest{IsOwner: false, UserID: "222"}, want: false},
		{name: "discord no identity not owner", source: "discord", request: ipc.ChatRequest{IsOwner: false}, want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			session := memory.Session{ID: "sesi", Source: testCase.source}
			if got := requestToolOwner(session, testCase.request); got != testCase.want {
				t.Fatalf("requestToolOwner(%q, %+v) = %t, want %t", testCase.source, testCase.request, got, testCase.want)
			}
			options := buildToolExecuteOptions(session, testCase.request, !testCase.want)
			if options.IsOwner != testCase.want {
				t.Fatalf("buildToolExecuteOptions IsOwner = %t, want %t", options.IsOwner, testCase.want)
			}
		})
	}
}
