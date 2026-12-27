package benchmark

import (
	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"testing"
)

func TestBuiltinDatasetSource(t *testing.T) {
	if got := fmt.Sprintf("%x", sha256.Sum256(originalTasks)); got != "f304eeac9e3e38d64c9d9c91670be7df405153a11cf217e99a190ded9a6d3d91" {
		t.Fatalf("source digest = %s", got)
	}
	var source []Task
	if err := json.Unmarshal(originalTasks, &source); err != nil {
		t.Fatal(err)
	}
	d, err := BuiltinDataset()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Tasks) != 100 || len(source) != 100 || d.Version != 1 || d.ID == "" || len(d.Hash) != 64 {
		t.Fatal("unexpected builtin dataset metadata")
	}
	groups := map[string]int{}
	for i, task := range d.Tasks {
		want := source[i]
		if task.ID != i+1 || task.ID != want.ID || task.Group != want.Group || task.Prompt != want.Prompt || !bytes.Equal(task.Answer, want.Answer) || task.Method != "json-answer" {
			t.Fatalf("source mismatch at row %d", i+1)
		}
		disputed := task.ID == 13 || task.ID == 37 || task.ID == 47 || task.ID == 85
		if (task.Disputed != "") != disputed {
			t.Fatalf("unexpected dispute at row %d", i+1)
		}
		groups[task.Group]++
	}
	if len(groups) != 10 {
		t.Fatal(groups)
	}
	for group, count := range groups {
		if count != 10 {
			t.Fatalf("%s: %d tasks", group, count)
		}
	}
}

func TestDatasetSnapshot(t *testing.T) {
	d, err := DecodeDataset([]byte(`{"name":"Набор","tasks":[
		{"id":1,"group":"A","prompt":" Q ","answer":null},
		{"id":2,"group":"B","prompt":"P","answer":{"z":9007199254740993,"a":false}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(d.Tasks[0].Answer) != "null" || d.Tasks[0].Prompt != " Q " || d.Tasks[0].Method != "json-answer" {
		t.Fatal(d.Tasks[0])
	}
	wantHash := d.Hash
	d.Hash = "untrusted"
	d.Tasks[1].Answer = jsontext.Value(`{ "a":false, "z":9007199254740993 }`)
	snapshot, err := ValidateDataset(d)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Hash != wantHash || !bytes.Equal(snapshot.Tasks[1].Answer, d.Tasks[1].Answer) {
		t.Fatal(snapshot)
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := DecodeDataset(raw)
	if err != nil || reopened.Hash != snapshot.Hash {
		t.Fatalf("roundtrip: %s, %v", reopened.Hash, err)
	}
	d.Tasks[0].Prompt = "edited"
	d.Tasks[1].Answer[0] = ' '
	if snapshot.Tasks[0].Prompt != " Q " || snapshot.Tasks[1].Answer[0] != '{' {
		t.Fatal("validation retained caller buffers")
	}
	reopened.Tasks[0].Prompt = "edited"
	edited, err := ValidateDataset(reopened)
	if err != nil || edited.Hash == snapshot.Hash {
		t.Fatalf("stale hash: %v", err)
	}
}

func TestDecodeDatasetRejectsBadRows(t *testing.T) {
	const valid = `{"id":1,"group":"A","prompt":"P","answer":false}`
	for _, row := range []string{
		`{"id":1,"group":"B","prompt":"Q","answer":null}`,
		`{"id":"2","group":"B","prompt":"Q","answer":1}`,
		`{"id":2,"group":"B","prompt":"Q"}`,
		`{"id":2,"group":"B","prompt":"Q","answer":1,"answer":null}`,
		`{"id":2,"group":"B","prompt":"Q","answer":{"a":1,"a":2}}`,
		`{"id":2,"group":"B","prompt":"Q","answer":1,"tool":"run"}`,
		`{"id":2,"group":"B","prompt":"Q","answer":1,"method":null}`,
		`{"id":2,"group":"B","prompt":"Q","answer":1,"method":"run"}`,
		`{"id":2,"group":"B","prompt":"Q","answer":1,"disputed":false}`,
		`{"id":2,"group":" ","prompt":"Q","answer":1}`,
		`{"id":2,"group":"B","prompt":"\n","answer":1}`,
		`{"id":2,"group":"B","prompt":false,"answer":1}`,
		`{"id":2,"group":[],"prompt":"Q","answer":1}`,
		`null`, `[]`, `{}`,
	} {
		_, err := DecodeDataset([]byte(`{"name":"D","tasks":[` + valid + "," + row + `]}`))
		if err == nil || !strings.Contains(err.Error(), "строка 2") {
			t.Errorf("row %s: %v", row, err)
		}
	}
	for _, input := range []string{
		`{"name":"D","tasks":[]}`, `{"name":"D","name":"B","tasks":[` + valid + `]}`,
		`{"name":"D","tasks":[` + valid + `],"other":true}`, `{"name":"D","tasks":[` + valid + `]} {}`,
		`{"name":"D","tasks":[` + valid + `],"version":null}`, `{"name":" ","tasks":[` + valid + `]}`,
	} {
		if _, err := DecodeDataset([]byte(input)); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestDatasetLimits(t *testing.T) {
	many := `{"name":"D","tasks":[` + strings.Repeat("{},", maxDatasetTasks) + `{}]}`
	if _, err := DecodeDataset([]byte(many)); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("строка %d", maxDatasetTasks+1)) {
		t.Fatalf("task count: %v", err)
	}
	if _, err := DecodeDataset(bytes.Repeat([]byte{' '}, MaxDatasetBytes+1)); err == nil || !strings.Contains(err.Error(), "байт") {
		t.Fatalf("file size: %v", err)
	}
	d, err := BuiltinDataset()
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Task){
		func(task *Task) { task.Prompt = strings.Repeat("x", maxPromptBytes+1) },
		func(task *Task) { task.Answer = bytes.Repeat([]byte{'1'}, maxAnswerBytes+1) },
		func(task *Task) { task.Answer = jsontext.Value(`{"x":1,"x":2}`) },
		func(task *Task) { task.Answer = jsontext.Value("null false") },
		func(task *Task) {
			task.Answer = jsontext.Value(strings.Repeat("[", maxAnswerDepth+1) + strings.Repeat("]", maxAnswerDepth+1))
		},
		func(task *Task) { task.Answer = nil },
		func(task *Task) { task.Group = strings.Repeat("a", 257) },
	} {
		task := d.Tasks[1]
		change(&task)
		edit := Dataset{Name: d.Name, Tasks: []Task{d.Tasks[0], task}}
		if _, err := ValidateDataset(edit); err == nil || !strings.Contains(err.Error(), "строка 2") {
			t.Errorf("bad task: %v", err)
		}
	}
	large := strings.Repeat("x", maxPromptBytes)
	for i := range 150 {
		d.Tasks = append(d.Tasks, Task{ID: 101 + i, Group: "G", Prompt: large, Answer: jsontext.Value("null")})
	}
	if _, err := ValidateDataset(d); err == nil || !strings.Contains(err.Error(), "строка") {
		t.Fatalf("oversize draft: %v", err)
	}
}
