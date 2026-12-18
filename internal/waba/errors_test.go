package waba

import (
	"strings"
	"testing"
)

func TestHintExplainsErrors(t *testing.T) {
	for _, tc := range []struct {
		err  APIError
		want string
	}{
		{APIError{Code: 131005}, "não tem permissão"},
		{APIError{Code: 210}, "não tem permissão"},
		{APIError{Code: 190}, "venceu"},
		{APIError{Code: 138006}, "não deu permissão de ligação"},
		{APIError{Code: 131055, Message: "Graph API calls are not allowed for SIP enabled numbers"}, "SIP"},
		{APIError{Code: 131055}, "A Meta recusou"},
		{APIError{Code: 0, Status: 502}, "A Meta recusou"},
		{APIError{Code: 999999}, "A Meta recusou"},
	} {
		if h := tc.err.Hint(); !strings.Contains(h, tc.want) {
			t.Errorf("code %d: %q does not contain %q", tc.err.Code, h, tc.want)
		}
	}
}
