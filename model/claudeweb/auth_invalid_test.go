package claudeweb

import (
	"strings"
	"testing"
)

// 12/15 22:38-23:18 moonds' account answered every new conversation so: an organization refused
func TestAnInvalidAuthorizationSetsTheAccountAside(t *testing.T) {
	body := `{"error":{"details":{"error_visibility":"user_facing"},"message":"Invalid authorization","type":"permission_error"},"type":"error"}`
	if !isAuthInvalid(body) || !isOrgRefused(body) {
		t.Errorf("moonds' 400 is not taken as the account refused: %s", body)
	}
	for _, other := range []string{
		`您当前账号的模型 claude-opus-5-5-medium-thinking 使用次数已达到限制`,
		`{"error":{"message":"messages: text content blocks must be non-empty","type":"invalid_request_error"}}`,
		`你当前的车暂时无法使用，请重新选择车辆`,
	} {
		if isAuthInvalid(other) {
			t.Errorf("taken as an invalid authorization: %s", other)
		}
	}
	if !isOrgRefused("This organization can't receive replies from Claude") {
		t.Error("f5cc6a35's refusal is no longer one")
	}
	if !strings.Contains(authInvalidFmt, "renew its cookie") {
		t.Error("the log does not say what to renew")
	}
}
