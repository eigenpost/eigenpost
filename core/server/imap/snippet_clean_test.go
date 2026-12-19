package imap

import (
	"testing"

	"github.com/emersion/go-imap/v2"
)

// The words of a plain-text body, without what a newsletter's generator
// leaves around them.
func TestSnippet_PlainTextClutter(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, body, want string }{
		{"link in angle brackets", "The Winter Sale Is Here <https://store.example.com/sale?x=1>\nFive games", "The Winter Sale Is Here Five games"},
		{"link in round brackets", "Thanks for the ride! EXAMPLE ( https://example.com/?userId=1 ) Bye", "Thanks for the ride! EXAMPLE Bye"},
		{"markdown links", "[The Sale ](https://example.com/a) [Pot Set](https://example.com/b)", "The Sale Pot Set"},
		{"link in the text", "Online version: https://www.news.example.com/u/gm.php?prm=abc Hello", "Online version: news.example.com Hello"},
		{"link only", "https://example.com/a/b?c=d", "example.com"},
		{"html in the text", "New Template <table cellpadding=0 style='a:b'><tr><td>Weekly Deals</td></tr>", "New Template Weekly Deals"},
		{"tag cut off", "New Template <table cellpadding=0 style='a:b", "New Template"},
		{"rules", "Check out your latest matches\n-----------------\n====\nGo", "Check out your latest matches Go"},
		{"ordinary signs stay", "5 < 6 and <bob@example.com> -- see #12 (soon) [draft] a-b", "5 < 6 and <bob@example.com> -- see #12 (soon) [draft] a-b"},
		{"entities", "jetzt hei&szlig;t es &lt;table width=1&gt;noch &amp; n&ouml;cher", "jetzt heißt es noch & nöcher"},
		{"nothing but brackets", "<https://example.com/a>", "<https://example.com/a>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			part := &imap.BodyStructureSinglePart{Type: "text", Subtype: "plain", Size: uint32(len(tt.body))}
			if got := buildSnippet([]byte(tt.body), snippetSource{path: "1", part: part}); got != tt.want {
				t.Errorf("buildSnippet(%q) = %q, want %q", tt.body, got, tt.want)
			}
		})
	}
}

// An HTML body whose visible text is itself markup, as a broken template sends.
func TestSnippet_MarkupAsHTMLText(t *testing.T) {
	t.Parallel()
	body := `<p>New Template &lt;table cellpadding=0 style='a:b'&gt; Weekly Deals https://www.example.com/a?b=c</p>`
	part := &imap.BodyStructureSinglePart{Type: "text", Subtype: "html", Size: uint32(len(body))}
	if got, want := buildSnippet([]byte(body), snippetSource{path: "1", part: part, html: true}), "New Template Weekly Deals example.com"; got != want {
		t.Errorf("buildSnippet = %q, want %q", got, want)
	}
}
