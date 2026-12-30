package bizpack

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadDirKpMall(t *testing.T) {
	p, err := LoadDir(os.DirFS("testdata/kp-mall"))
	if err != nil {
		t.Fatalf("LoadDir(testdata/kp-mall) unexpected error: %v", err)
	}

	if p.Manifest.APIVersion != APIVersionV02 {
		t.Fatalf("Manifest.APIVersion = %q, want %q", p.Manifest.APIVersion, APIVersionV02)
	}
	if p.Manifest.ID != "kp-mall" {
		t.Fatalf("Manifest.ID = %q, want kp-mall", p.Manifest.ID)
	}
	if p.Manifest.SecurityEpoch != 1 {
		t.Fatalf("Manifest.SecurityEpoch = %d, want 1", p.Manifest.SecurityEpoch)
	}
	if p.Manifest.Auth.PermissionKeysRequest != "mall.auth.permission_keys" {
		t.Fatalf("Auth.PermissionKeysRequest = %q", p.Manifest.Auth.PermissionKeysRequest)
	}

	if len(p.Shared) != 1 {
		t.Fatalf("len(Shared) = %d, want 1", len(p.Shared))
	}
	if got := SharedCanonicalID(p.Shared[0].ID, "money_fen"); got != "mall.money_fen" {
		t.Fatalf("SharedCanonicalID(mall.common, money_fen) = %q, want mall.money_fen", got)
	}
	if got := SharedCanonicalID(p.Shared[0].ID, "mall.money_fen"); got != "mall.money_fen" {
		t.Fatalf("SharedCanonicalID(mall.common, mall.money_fen) = %q, want mall.money_fen", got)
	}

	if len(p.Requests) != 7 {
		t.Fatalf("len(Requests) = %d, want 7", len(p.Requests))
	}
	if len(p.UploadChannels) != 1 {
		t.Fatalf("len(UploadChannels) = %d, want 1", len(p.UploadChannels))
	}
	if len(p.ValueSets) != 1 {
		t.Fatalf("len(ValueSets) = %d, want 1", len(p.ValueSets))
	}
	if len(p.Objects) != 3 {
		t.Fatalf("len(Objects) = %d, want 3", len(p.Objects))
	}
	if len(p.Mappings) != 2 {
		t.Fatalf("len(Mappings) = %d, want 2", len(p.Mappings))
	}
	if len(p.Operations) != 3 {
		t.Fatalf("len(Operations) = %d, want 3", len(p.Operations))
	}

	opsByID := make(map[string]Operation, len(p.Operations))
	for _, op := range p.Operations {
		opsByID[op.ID] = op
	}
	if _, ok := opsByID["mall.product.create_basic"]; !ok {
		t.Fatalf("missing operation mall.product.create_basic")
	}
	setLevelOp, ok := opsByID["mall.product.set_level_price"]
	if !ok {
		t.Fatalf("missing operation mall.product.set_level_price")
	}
	if setLevelOp.Aspect != "level_price" {
		t.Fatalf("set_level_price.Aspect = %q, want level_price", setLevelOp.Aspect)
	}
	if len(setLevelOp.Requires) != 1 || setLevelOp.Requires[0].SatisfiableByAspect != "basic" {
		t.Fatalf("set_level_price.Requires unexpected: %+v", setLevelOp.Requires)
	}
	if setLevelOp.Commit == nil || setLevelOp.Commit.Mode != "read_modify_write" {
		t.Fatalf("set_level_price.Commit unexpected: %+v", setLevelOp.Commit)
	}

	if len(p.UISections) != 1 || p.UISections[0].ForOperation != "mall.product.set_level_price" {
		t.Fatalf("UISections unexpected: %+v", p.UISections)
	}
	if len(p.Evidence) != 15 {
		t.Fatalf("len(Evidence) = %d, want 15", len(p.Evidence))
	}
	if len(p.Conflicts) != 1 || p.Conflicts[0].Status != "resolved" {
		t.Fatalf("Conflicts unexpected: %+v", p.Conflicts)
	}

	if got := p.Sources["operation:mall.product.create_basic"]; got != "operations/product.yaml" {
		t.Fatalf("Sources[operation:mall.product.create_basic] = %q, want operations/product.yaml", got)
	}

	rawJSON, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("json.Marshal(Pack) failed: %v", err)
	}
	var roundTrip Pack
	if err := json.Unmarshal(rawJSON, &roundTrip); err != nil {
		t.Fatalf("json.Unmarshal(Pack) failed: %v", err)
	}
	if len(roundTrip.Operations) != len(p.Operations) {
		t.Fatalf("roundTrip operations = %d, want %d", len(roundTrip.Operations), len(p.Operations))
	}
}

func TestLoadSingleFileMultiDoc(t *testing.T) {
	dirPack, err := LoadDir(os.DirFS("testdata/kp-mall"))
	if err != nil {
		t.Fatalf("LoadDir failed: %v", err)
	}

	files := []string{
		"pack.yaml",
		"shared/common.yaml",
		"requests/product.yaml",
		"objects/product.yaml",
		"operations/product.yaml",
		"ui/level_price.yaml",
		"evidence/product.yaml",
	}
	var parts []string
	parts = append(parts, "---\n# leading empty document\n")
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join("testdata/kp-mall", rel))
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", rel, err)
		}
		parts = append(parts, string(b))
	}
	parts = append(parts, "") // trailing ---
	combined := strings.Join(parts, "\n---\n")

	singlePack, err := LoadSingleFile(strings.NewReader(combined), "kp-mall.bundle.yaml")
	if err != nil {
		t.Fatalf("LoadSingleFile unexpected error: %v", err)
	}

	if singlePack.Manifest.ID != dirPack.Manifest.ID {
		t.Fatalf("Manifest.ID = %q, want %q", singlePack.Manifest.ID, dirPack.Manifest.ID)
	}
	if len(singlePack.Shared) != len(dirPack.Shared) ||
		len(singlePack.Requests) != len(dirPack.Requests) ||
		len(singlePack.UploadChannels) != len(dirPack.UploadChannels) ||
		len(singlePack.ValueSets) != len(dirPack.ValueSets) ||
		len(singlePack.Objects) != len(dirPack.Objects) ||
		len(singlePack.Mappings) != len(dirPack.Mappings) ||
		len(singlePack.Operations) != len(dirPack.Operations) ||
		len(singlePack.UISections) != len(dirPack.UISections) ||
		len(singlePack.Evidence) != len(dirPack.Evidence) ||
		len(singlePack.Conflicts) != len(dirPack.Conflicts) {
		t.Fatalf("single-file counts mismatch dir counts")
	}

	// Verify default directory scan (no includes) preserves duplicate IDs for Validate and records first source.
	memFS := fstest.MapFS{
		"pack.yaml": &fstest.MapFile{Data: []byte(`apiVersion: bizpack.fde.dev/v0.2
kind: pack
id: demo-pack
version: 0.1.0
security_epoch: 1
title: "on"
auth:
  type: oauth2
`)},
		"requests/a.yaml": &fstest.MapFile{Data: []byte(`apiVersion: bizpack.fde.dev/v0.2
kind: request
id: demo.item.get
effect: read
method: GET
path: /api/item
`)},
		"requests/b.yaml": &fstest.MapFile{Data: []byte(`apiVersion: bizpack.fde.dev/v0.2
kind: request
id: demo.item.get
effect: read
method: GET
path: /api/item2
`)},
		"tests/fixtures.yaml": &fstest.MapFile{Data: []byte(`not_a_bizpack_doc: true`)},
	}
	dupPack, err := LoadDir(memFS)
	if err != nil {
		t.Fatalf("LoadDir(memFS) unexpected error: %v", err)
	}
	if len(dupPack.Requests) != 2 {
		t.Fatalf("duplicate IDs must be preserved in slice, got len=%d", len(dupPack.Requests))
	}
	if got := dupPack.Sources["request:demo.item.get"]; got != "requests/a.yaml" {
		t.Fatalf("Sources[request:demo.item.get] = %q, want requests/a.yaml", got)
	}
}

func TestLoadRejectsUnknownFieldAndYamlQuirks(t *testing.T) {
	validPackHeader := `apiVersion: bizpack.fde.dev/v0.2
kind: pack
id: bad-pack
version: 1.0.0
security_epoch: 1
auth:
  type: oauth2
`
	cases := []struct {
		name     string
		fileName string
		yaml     string
	}{
		{
			name:     "unknown field base_url in pack.yaml",
			fileName: "pack.yaml",
			yaml: validPackHeader + `base_url: https://kp.example.com
`,
		},
		{
			name:     "unknown field token in request",
			fileName: "requests/bad_token.yaml",
			yaml: validPackHeader + `---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: mall.bad.req
effect: read
method: GET
path: /admin/test
token: secret-token
`,
		},
		{
			name:     "mismatched apiVersion",
			fileName: "bad_version.yaml",
			yaml: `apiVersion: bizpack.fde.dev/v0.1
kind: pack
id: bad-pack
version: 1.0.0
security_epoch: 1
auth:
  type: oauth2
`,
		},
		{
			name:     "unknown kind",
			fileName: "bad_kind.yaml",
			yaml: validPackHeader + `---
apiVersion: bizpack.fde.dev/v0.2
kind: connector
id: mall.conn
`,
		},
		{
			name:     "yaml anchor and alias rejected",
			fileName: "alias_bomb.yaml",
			yaml: validPackHeader + `---
apiVersion: bizpack.fde.dev/v0.2
kind: object
id: mall.alias_obj
title: &a 商品
scope_ref: *a
identity:
  key: id
`,
		},
		{
			name:     "unquoted yaml 1.1 implicit boolean on",
			fileName: "implicit_on.yaml",
			yaml: validPackHeader + `---
apiVersion: bizpack.fde.dev/v0.2
kind: object
id: mall.bool_on
title: on
identity:
  key: id
`,
		},
		{
			name:     "unquoted yaml 1.1 implicit boolean yes",
			fileName: "implicit_yes.yaml",
			yaml: validPackHeader + `---
apiVersion: bizpack.fde.dev/v0.2
kind: object
id: mall.bool_yes
title: YES
identity:
  key: id
`,
		},
		{
			name:     "unquoted yaml 1.1 implicit boolean off",
			fileName: "implicit_off.yaml",
			yaml: validPackHeader + `---
apiVersion: bizpack.fde.dev/v0.2
kind: object
id: mall.bool_off
title: off
identity:
  key: id
`,
		},
		{
			name:     "unquoted yaml 1.1 implicit boolean no",
			fileName: "implicit_no.yaml",
			yaml: validPackHeader + `---
apiVersion: bizpack.fde.dev/v0.2
kind: object
id: mall.bool_no
title: No
identity:
  key: id
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadSingleFile(strings.NewReader(tc.yaml), tc.fileName)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.fileName) {
				t.Fatalf("error %q must contain file name %q", err.Error(), tc.fileName)
			}
		})
	}

	t.Run("LoadDir reports offending included file path", func(t *testing.T) {
		badFS := fstest.MapFS{
			"pack.yaml": &fstest.MapFile{Data: []byte(validPackHeader)},
			"requests/leaked_env.yaml": &fstest.MapFile{Data: []byte(`apiVersion: bizpack.fde.dev/v0.2
kind: request
id: mall.bad.req
effect: read
method: GET
path: /admin/x
flag: on
`)},
		}
		_, err := LoadDir(badFS)
		if err == nil {
			t.Fatalf("expected LoadDir error, got nil")
		}
		if !strings.Contains(err.Error(), "requests/leaked_env.yaml") {
			t.Fatalf("error %q must contain requests/leaked_env.yaml", err.Error())
		}
	})
}
