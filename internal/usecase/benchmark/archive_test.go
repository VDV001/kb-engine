package benchmark

import (
	"reflect"
	"testing"
)

func TestBenchmarkArchive(t *testing.T) {
	run, err := Archive()
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Results) != 300 || !run.Archived {
		t.Fatal("archive size or origin")
	}
	for _, m := range run.Config.Models {
		if m.Provider == "" || m.Routing != "strict" {
			t.Fatal("missing requested route")
		}
	}
	for _, r := range run.Results {
		if r.FirstMS != nil || r.Provider != "" || r.StatusCode != 200 || r.ResponseModel != r.ModelID {
			t.Fatal("incorrect archive provenance")
		}
	}
	report := Evaluate(run, Filter{})
	adjusted := Evaluate(run, Filter{ExcludeDisputed: true})
	if len(report.Rows) != 300 || report.CommonTasks != 100 || report.MismatchTasks != 8 || adjusted.CommonTasks != 96 || !report.Comparable || !reflect.DeepEqual(report.Models, report.CommonModels) {
		t.Fatal("archive intersections")
	}
	for i, w := range []struct {
		strict, mild, valid, adjusted, input, output int
		cost                                         int64
		median                                       float64
		p95                                          int64
	}{
		{99, 99, 100, 95, 8256, 31252, 11516120000, 1457, 2520},
		{93, 97, 95, 89, 13053, 9407, 6008800000, 1155.5, 1731},
		{97, 98, 99, 94, 11294, 12309, 4289140000, 1105.5, 1684},
	} {
		m := report.Models[i]
		if m.N != 100 || m.Strict != w.strict || m.Mild != w.mild || m.Valid != w.valid ||
			adjusted.Models[i].Strict != w.adjusted || m.Input != int64(w.input) || m.Output != int64(w.output) ||
			m.CostPico == nil || *m.CostPico != w.cost || m.CostCorrectPico == nil ||
			*m.CostCorrectPico != (w.cost+int64(w.strict)/2)/int64(w.strict) ||
			m.MedianMS == nil || *m.MedianMS != w.median || m.P95MS == nil || *m.P95MS != w.p95 ||
			m.FirstMedianMS != nil || m.FirstP95MS != nil {
			t.Errorf("model %d: %+v adjusted %d", i, m, adjusted.Models[i].Strict)
		}
	}
	if report.Models[2].Errors["length"] != 1 || report.Models[1].Errors["markdown"] != 4 {
		t.Fatal("length/markdown")
	}
	groups := map[string]bool{}
	for _, task := range run.Config.Dataset.Tasks {
		groups[task.Group] = true
	}
	sums := make([]int, 3)
	for group := range groups {
		part := Evaluate(run, Filter{Group: group})
		if part.CommonTasks != 10 {
			t.Fatalf("group %s: %d", group, part.CommonTasks)
		}
		for i, m := range part.Models {
			sums[i] += m.Strict
		}
	}
	if !reflect.DeepEqual(sums, []int{99, 93, 97}) {
		t.Fatal(sums)
	}
}
