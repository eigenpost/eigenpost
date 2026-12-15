package auth

import (
	"encoding/json"
	"flag"
	"os"
	"testing"
)

var updateVectors = flag.Bool("update-vectors", false, "write testdata/system-mail-vectors.json from the renderer")

// mailVector is one rendering both the webmail and the bundled server must
// make: testdata/system-mail-vectors.json, kept with the same content in
// the server's repository (identity/testdata), never shared as code.
type mailVector struct {
	Name     string            `json:"name"`
	Kind     string            `json:"kind"`
	Language string            `json:"language"`
	Values   map[string]string `json:"values,omitempty"`
	Look     MailLook          `json:"look"`
	Want     RenderedMail      `json:"want"`
}

const mailVectorsFile = "testdata/system-mail-vectors.json"

func TestSystemMailVectors(t *testing.T) {
	buf, err := os.ReadFile(mailVectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	var vectors []mailVector
	if err := json.Unmarshal(buf, &vectors); err != nil {
		t.Fatal(err)
	}
	for i, v := range vectors {
		got, err := RenderSystemMail(v.Kind, v.Language, v.Values, v.Look)
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		if *updateVectors {
			vectors[i].Want = got
			continue
		}
		if got != v.Want {
			t.Errorf("%s:\ngot  %#v\nwant %#v", v.Name, got, v.Want)
		}
	}
	if *updateVectors {
		out, err := json.MarshalIndent(vectors, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mailVectorsFile, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
