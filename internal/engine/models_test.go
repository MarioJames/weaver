package engine

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverOpenCodeModelsUsesTheSelectedAccount(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, "opencode.db")
	if err := os.WriteFile(db, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
test "$*" = 'models --standalone' || exit 4
test "$OPENCODE_DB" = "$EXPECTED_MODEL_ACCOUNT_DB" || exit 5
test "$OPENCODE_DISABLE_PROJECT_CONFIG" = 1 || exit 6
test "$XDG_CONFIG_HOME" = "${EXPECTED_MODEL_ACCOUNT_DB%/*}/config" || exit 7
test -f "$OPENCODE_CONFIG" || exit 8
printf '%s\n' 'opencode-go/muse-ember-1.1-free' 'model catalog complete' 'local/vendor/model'
`
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("EXPECTED_MODEL_ACCOUNT_DB", db)
	got, err := DiscoverOpenCodeModels(context.Background(), Account{Engine: "opencode", Kind: "subscription", AuthDir: root})
	if err != nil {
		t.Fatal(err)
	}
	want := []ModelOption{
		{ID: "opencode-go/muse-ember-1.1-free", Name: "opencode-go/muse-ember-1.1-free"},
		{ID: "local/vendor/model", Name: "local/vendor/model"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("models = %#v, want %#v", got, want)
	}
}
