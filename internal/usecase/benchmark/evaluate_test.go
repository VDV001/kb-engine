package benchmark

import (
	"encoding/json/jsontext"
	"reflect"
	"testing"
)

func TestBenchmarkVerdicts(t *testing.T) {
	for _, c := range []struct {
		expected, raw, reason string
		mild                  bool
	}{
		{"false", `{"answer":false}`, "", true},
		{"0", `{"answer":false}`, "type", false},
		{"0", `{"answer":0.0}`, "", true},
		{"null", `{"answer":null}`, "", true},
		{"null", `{}`, "missing", false},
		{"false", `{"answer":null}`, "type", false},
		{"1", `{"answer":1,"extra":false}`, "extra", false},
		{"1", `{"answer":2,"answ\u0065r":1}`, "duplicate", false},
		{"1", `{"answer":{"x":1,"x":2}}`, "duplicate", false},
		{"1", `{"answer":1}{}`, "invalid_json", false},
		{"1", `{"answer":"01.0"}`, "type", true},
		{"1", `{"answer":"1e0"}`, "type", false},
		{"1", "```JSON\n{\"answer\":\"1\"}\n```", "markdown", true},
		{"1", "  ", "empty", false},
		{"9007199254740993", `{"answer":9007199254740992}`, "content", false},
		{`{"x":[1,true],"y":null}`, `{"answer":{"y":null,"x":[1.0,true]}}`, "", true},
		{`[1,2]`, `{"answer":[2,1]}`, "content", false},
	} {
		v := grade(Result{State: Completed, Answer: c.raw}, Model{}, Task{Answer: jsontext.Value(c.expected)})
		if v.Error != c.reason || v.Strict != (c.reason == "") || v.Mild != c.mild {
			t.Errorf("%q vs %q: %+v", c.raw, c.expected, v)
		}
	}
}

func TestBenchmarkIntersectionAndCost(t *testing.T) {
	run := Run{Config: Config{Dataset: Dataset{Version: 2, Tasks: []Task{{ID: 1, Answer: jsontext.Value("0")}, {ID: 2, Answer: jsontext.Value("0")}, {ID: 3, Answer: jsontext.Value("0")}}}, Models: []Model{{ID: "a"}, {ID: "b"}}},
		Results: []Result{
			{TaskID: 1, ModelID: "a", State: Completed, Answer: `{"answer":0}`, CostPico: new(int64(2)), TotalMS: new(int64(1))},
			{TaskID: 1, ModelID: "b", State: Failed, CostPico: new(int64(0))},
			{TaskID: 2, ModelID: "a", State: Completed, Answer: `{"answer":1}`, CostPico: new(int64(5)), TotalMS: new(int64(4))},
			{TaskID: 2, ModelID: "b", State: Pending},
			{TaskID: 3, ModelID: "b", State: Reserved},
		}}
	report := Evaluate(run, Filter{})
	a, b := report.Models[0], report.Models[1]
	if report.Version != 2 || report.CommonTasks != 1 || report.CommonModels[0].N != 1 || a.N != 2 || b.N != 1 || *a.CostCorrectPico != 7 || *a.MedianMS != 2.5 || *a.P95MS != 4 || b.CostCorrectPico != nil || *b.CostPico != 0 {
		t.Fatalf("%+v", report)
	}
	run.Results[2].CostPico = nil
	partial := Evaluate(run, Filter{}).Models[0]
	if partial.CostKnown != 1 || partial.KnownPico != 2 || partial.CostPico != nil || partial.CostCorrectPico != nil {
		t.Fatal(partial)
	}
	run.Config.Models[1].Reasoning = "high"
	if Evaluate(run, Filter{}).Comparable {
		t.Fatal("different reasoning settings")
	}
	empty := Evaluate(run, Filter{Group: "absent"})
	if empty.Models[0].Accuracy != nil || empty.Models[0].MedianMS != nil || empty.Models[0].CostPico != nil || empty.Comparable {
		t.Fatal(empty)
	}
	if !reflect.DeepEqual(empty, Evaluate(run, Filter{Group: "absent"})) {
		t.Fatal("unstable report")
	}
}
