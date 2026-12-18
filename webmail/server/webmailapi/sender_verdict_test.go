package webmailapi

import "testing"

// The vectors in docs/api/messages.md#test-vectors-sender-verification, for an
// account on mail.example.org.
func TestSenderVerified(t *testing.T) {
	t.Parallel()
	const from = "Bob <bob@example.net>"
	tests := []struct {
		verdict string
		want    bool
	}{
		{"mail.example.org; dmarc=pass header.from=example.net", true},
		{"mail.example.org; dkim=pass header.d=example.net; spf=fail", true},
		{"mail.example.org; dkim=pass header.d=other.example", false},
		{"evil.example; dmarc=pass header.from=example.net", false},
		{"", false},
		{"mail.example.org; dmarc=fail header.from=example.net", false},
		{"mail.example.org; dmarc=pass header.from=other.example", false},
	}
	for _, tt := range tests {
		if got := SenderVerified(tt.verdict, "mail.example.org", from); got != tt.want {
			t.Errorf("SenderVerified(%q) = %v, want %v", tt.verdict, got, tt.want)
		}
	}
}

// Gmail's and Exchange Online's verdicts, From a newsletter's address.
func TestSenderVerified_Providers(t *testing.T) {
	t.Parallel()
	const from = "Example <jobalerts-noreply@example.test>"
	tests := []struct {
		name, verdict, authservID string
		want                      bool
	}{
		{"google", "mx.google.com; dmarc=pass header.from=example.test", GoogleAuthservID, true},
		{"google, another name", "mx.example.org; dmarc=pass header.from=example.test", GoogleAuthservID, false},
		{"microsoft", "spf=pass smtp.mailfrom=bounce.example.test; dkim=pass header.d=example.test; dmarc=pass action=none header.from=example.test", MicrosoftAuthservID, true},
		{"microsoft, dmarc fail", "spf=pass smtp.mailfrom=bounce.example.test; dkim=pass header.d=bounce.example.test; dmarc=fail action=none header.from=example.test", MicrosoftAuthservID, false},
		{"microsoft, named verdict", "mx.example.org; dmarc=pass header.from=example.test", MicrosoftAuthservID, false},
		{"outlook.com", "mx.microsoft.com; spf=pass (sender IP is 192.0.2.1) smtp.mailfrom=bounce.example.test; dkim=pass (signature was verified) header.d=example.test;dmarc=pass action=none header.from=example.test;compauth=pass reason=100", MicrosoftAuthservID, true},
		{"outlook.com, dmarc fail", "mx.microsoft.com; dkim=pass header.d=bounce.example.test; dmarc=fail action=none header.from=example.test", MicrosoftAuthservID, false},
		{"empty authserv-id", "; dmarc=pass header.from=example.test", "mail.example.org", false},
	}
	for _, tt := range tests {
		if got := SenderVerified(tt.verdict, tt.authservID, from); got != tt.want {
			t.Errorf("%s: SenderVerified(%q) = %v, want %v", tt.name, tt.verdict, got, tt.want)
		}
	}
}
