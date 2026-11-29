package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// cliSchema is cli.schema.json, read once.
var cliSchema = sync.OnceValues(func() (map[string]any, error) {
	data, err := os.ReadFile(filepath.Join("..", "cli.schema.json"))
	if err != nil {
		return nil, err
	}
	var schema map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return schema, decoder.Decode(&schema)
})

// seen records each command id a JSON test validated, and whether it saw it succeed.
var seen = struct {
	sync.Mutex
	ok map[string]bool
}{ok: map[string]bool{}}

// checkJSON validates one --json run: one document on stdout and nothing else, the envelope and
// the command's result against cli.schema.json, and ok against the exit code.
func checkJSON(t *testing.T, args []string, r result) {
	t.Helper()
	name := "agent --json " + strings.Join(args, " ")
	schema, err := cliSchema()
	must(t, err)
	if r.stderr != "" {
		t.Fatalf("%s wrote to stderr: %q", name, r.stderr)
	}
	decoder := json.NewDecoder(strings.NewReader(r.stdout))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		t.Fatalf("%s printed no JSON document: %v\n%s", name, err, r.stdout)
	}
	if rest := r.stdout[decoder.InputOffset():]; rest != "\n" {
		t.Fatalf("%s printed more than one line of JSON: %q", name, rest)
	}
	if err := validate(schema, schema, doc, "$"); err != nil {
		t.Fatalf("%s: envelope: %v\n%s", name, err, r.stdout)
	}
	id, _ := doc["command"].(string)
	ok, _ := doc["ok"].(bool)
	resultSchema, known := schema["commands"].(map[string]any)[id]
	errorOnly := slices.Contains(schema["errorOnly"].(map[string]any)["enum"].([]any), any(id))
	switch {
	case !known && !errorOnly:
		t.Fatalf("%s: command %q is not in cli.schema.json", name, id)
	case ok && !known:
		t.Fatalf("%s: %q succeeded but is listed as error only", name, id)
	case ok && doc["error"] != nil, ok && doc["result"] == nil && doc["receipt"] == nil:
		t.Fatalf("%s: ok needs a result or a replayed receipt and no error\n%s", name, r.stdout)
	case !ok && doc["error"] == nil:
		t.Fatalf("%s: a failure needs an error\n%s", name, r.stdout)
	case ok && r.code != 0 && id != "doctor", !ok && r.code == 0:
		t.Fatalf("%s: ok=%v with exit %d", name, ok, r.code)
	}
	if doc["result"] != nil {
		if !known {
			t.Fatalf("%s: %q has no result schema but printed a result", name, id)
		}
		if err := validate(schema, resultSchema, doc["result"], "$.result"); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, r.stdout)
		}
	}
	// Without --action-id nothing has an action id or an outcome: a plain mutation runs as it did
	// before action ids. The mutations list stays a valid set of command ids.
	_ = slices.Contains(schema["mutations"].(map[string]any)["enum"].([]any), any(id))
	for _, field := range []string{"actionId", "outcome", "replayed", "unrecorded", "receipt"} {
		if _, has := doc[field]; has {
			t.Fatalf("%s: %s on %q without --action-id\n%s", name, field, id, r.stdout)
		}
	}
	seen.Lock()
	seen.ok[id] = seen.ok[id] || ok
	seen.Unlock()
}

// validate checks value against the subset of JSON Schema that cli.schema.json uses: $ref,
// oneOf, enum, type, properties, required, additionalProperties false and items.
func validate(root map[string]any, schema, value any, path string) error {
	switch schema := schema.(type) {
	case bool:
		if !schema {
			return fmt.Errorf("%s: no value is allowed here", path)
		}
		return nil
	case map[string]any:
		if target, ok := schema["$ref"].(string); ok {
			var node any = root
			for _, part := range strings.Split(strings.TrimPrefix(target, "#/"), "/") {
				node = node.(map[string]any)[part]
			}
			if node == nil {
				return fmt.Errorf("%s: unresolved %s", path, target)
			}
			return validate(root, node, value, path)
		}
		if options, ok := schema["oneOf"].([]any); ok {
			matched := 0
			var errs []string
			for _, option := range options {
				if err := validate(root, option, value, path); err == nil {
					matched++
				} else {
					errs = append(errs, err.Error())
				}
			}
			if matched != 1 {
				return fmt.Errorf("%s: matches %d of oneOf: %s", path, matched, strings.Join(errs, "; "))
			}
			return nil
		}
		if values, ok := schema["enum"].([]any); ok && !slices.ContainsFunc(values, func(v any) bool { return v == value }) {
			return fmt.Errorf("%s: %v is not one of %v", path, value, values)
		}
		if kind, ok := schema["type"]; ok {
			kinds := []any{kind}
			if list, ok := kind.([]any); ok {
				kinds = list
			}
			if !slices.ContainsFunc(kinds, func(k any) bool { return hasType(value, k.(string)) }) {
				return fmt.Errorf("%s: %T is not %v", path, value, kind)
			}
		}
		if object, ok := value.(map[string]any); ok {
			properties, _ := schema["properties"].(map[string]any)
			for _, key := range sortedKeys(object) {
				property, defined := properties[key]
				if !defined {
					if schema["additionalProperties"] == false {
						return fmt.Errorf("%s: unexpected field %s", path, key)
					}
					continue
				}
				if err := validate(root, property, object[key], path+"."+key); err != nil {
					return err
				}
			}
			required, _ := schema["required"].([]any)
			for _, key := range required {
				if _, ok := object[key.(string)]; !ok {
					return fmt.Errorf("%s: missing field %s", path, key)
				}
			}
		}
		if list, ok := value.([]any); ok && schema["items"] != nil {
			for i, item := range list {
				if err := validate(root, schema["items"], item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return fmt.Errorf("%s: invalid schema %T", path, schema)
}

func hasType(value any, kind string) bool {
	switch kind {
	case "null":
		return value == nil
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "integer":
		number, ok := value.(json.Number)
		return ok && !strings.ContainsAny(number.String(), ".eE")
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	}
	return false
}

func sortedKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// TestJSON replays every golden scenario with --json: each document validates against
// cli.schema.json and the exit codes equal the text form's. Then it checks that every command in
// the schema was seen to succeed, and every error only form to fail.
func TestJSON(t *testing.T) {
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) { scenario.run(t, true) })
	}
	t.Run("successes", jsonSuccesses)
	t.Run("refusals", jsonRefusals)
	if t.Failed() {
		return
	}
	schema, err := cliSchema()
	must(t, err)
	var missing []string
	for id := range schema["commands"].(map[string]any) {
		if !seen.ok[id] {
			missing = append(missing, id)
		}
	}
	for _, id := range schema["errorOnly"].(map[string]any)["enum"].([]any) {
		if _, ok := seen.ok[id.(string)]; !ok {
			missing = append(missing, id.(string))
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("no JSON test covers %s", strings.Join(missing, ", "))
	}
}

// jsonSuccesses runs the commands whose golden scenario only shows them failing.
func jsonSuccesses(t *testing.T) {
	f := newFixture(t, "hub")
	s := newTranscript(f, true)
	admin := f.workspace("admin")
	f.git(f.dir, "init", "--initial-branch=main", admin)
	f.write(filepath.Join(admin, "legacy.txt"), "legacy data\n")
	f.git(admin, "add", "legacy.txt")
	f.git(admin, "commit", "-m", "Legacy")
	if r := s.run(f, "adopt", "admin"); r.code != 0 || !strings.Contains(r.stdout, `"dirty":false`) {
		t.Fatalf("adopt: %+v", r)
	}
	s.run(f, "task", "new", "garden", "--slug", "audit", "Audit the speakers")
	s.run(f, "task", "close", "garden", "audit")
	garden := f.workspace("garden")
	f.write(filepath.Join(garden, "tasks/audit/RESULT.md"), "# audit\n\n"+
		"## Outcome\nVerified.\n## Changes\nNone.\n## Verification\nTests.\n## Learned\nNothing.\n## Open\nNone.\n")
	if r := s.run(f.with("PI_PROJECT=garden", "PI_TASK=audit"), "task", "finalize", "garden", "audit"); r.code != 0 {
		t.Fatalf("finalize: %+v", r)
	}
	if r := s.run(f.with("PI_PROJECT=garden"), "NEW-3"); !strings.Contains(r.stdout, `"opened":{`) {
		t.Fatalf("a new ticket did not open a task: %+v", r)
	}
}

// jsonRefusals checks that internal and server forms refuse --json before they run.
func jsonRefusals(t *testing.T) {
	f := newFixture(t, "hub")
	s := newTranscript(f, true)
	for _, args := range [][]string{{"--run", "garden"}, {"--task-run", "garden", "x"}, {"--digest-daily"},
		{"--remote-inbox"}, {"job", "--drain"}, {"ui"}, {"ui", "--port", "1"}} {
		r := s.run(f, args...)
		if r.code != 1 || !strings.Contains(r.stdout, `"command":"internal"`) || !strings.Contains(r.stdout, `"code":"usage"`) {
			t.Fatalf("%v: %+v", args, r)
		}
	}
	if f.exists(filepath.Join(f.workspace("garden"), ".agent")) {
		t.Fatal("a refused internal form ran")
	}
	laptop := newFixture(t, "laptop")
	r := newTranscript(laptop, true).run(laptop, "ls")
	if r.code != 1 || !strings.Contains(r.stdout, `"code":"refused"`) {
		t.Fatalf("--json through laptop dispatch: %+v", r)
	}
}
