package usage

import "testing"

// TestRefusalMissingKeyBeforeAnonymous pins review 低風險 #8: an anonymous
// question must be refused on a missing API key BEFORE anything is charged
// against the share's free allowance.
func TestRefusalMissingKeyBeforeAnonymous(t *testing.T) {
	service := &Service{}
	refused := service.refusal(&Context{Anonymous: true}, Provider{}, false, 0, nil, 0)
	if refused == nil || refused.Status != 503 {
		t.Fatalf("anonymous + missing key = %v, want the 503 refusal", refused)
	}
	// With a key present the anonymous request still skips the account quota.
	if refusal := service.refusal(&Context{Anonymous: true}, Provider{APIKey: "key"}, false, 0, nil, 0); refusal != nil {
		t.Fatalf("anonymous + key = %v, want nil", refusal)
	}
}
