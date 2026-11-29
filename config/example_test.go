package config

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// The example configuration must load, and mention every option the
// configuration has.
func TestExampleIsCompleteAndValid(t *testing.T) {
	data, err := os.ReadFile("../motoss.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data)
	if err != nil {
		t.Fatalf("motoss.example.yaml does not load: %v", err)
	}
	if _, err := c.Toss(); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	collectKeys(reflect.TypeOf(Config{}), keys)
	for k := range keys {
		if !regexp.MustCompile(`(?m)^\s*(- )?` + regexp.QuoteMeta(k) + `:`).Match(data) {
			t.Errorf("option %q is not in motoss.example.yaml", k)
		}
	}
}

func collectKeys(t reflect.Type, keys map[string]bool) {
	for t.Kind() == reflect.Ptr || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("yaml"), ",")
		if len(tag) > 1 && tag[1] == "inline" {
			collectKeys(f.Type, keys)
			continue
		}
		if tag[0] != "" && tag[0] != "-" {
			keys[tag[0]] = true
		}
		collectKeys(f.Type, keys)
	}
}
