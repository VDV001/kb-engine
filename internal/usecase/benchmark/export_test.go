package benchmark

import (
	"bytes"
	"encoding/csv"
	"encoding/json/jsontext"
	"strings"
	"testing"
)

func TestBenchmarkSafeExport(t *testing.T) {
	const secret = "connection-secret"
	const group = "  \t=SUM(1,2)"
	const prompt = "<script>alert(1)</script>"
	run := Run{Reason: secret, Config: Config{ConnectionScope: secret, Models: []Model{{ID: "@bad", Connection: secret, Provider: secret}}, Dataset: Dataset{Tasks: []Task{
		{ID: 1, Group: group, Prompt: prompt, Answer: jsontext.Value(`"reference-only"`)},
		{ID: 2, Group: "other", Prompt: "excluded", Answer: jsontext.Value("0")},
	}}}, Results: []Result{{TaskID: 1, ModelID: "@bad", State: Completed, Answer: "\n+raw-only", Reason: secret}, {TaskID: 2, ModelID: "@bad", State: Completed, Answer: "excluded"}}}
	for _, format := range []string{"csv", "html"} {
		for _, include := range []bool{false, true} {
			data, err := Export(run, Filter{Group: group}, format, include)
			if err != nil {
				t.Fatal(err)
			}
			again, err := Export(run, Filter{Group: group}, format, include)
			if err != nil || !bytes.Equal(data, again) {
				t.Fatal("unstable export")
			}
			body := string(data)
			if strings.Contains(body, secret) || strings.Contains(body, "excluded") {
				t.Fatal("unexpected private field")
			}
			for _, s := range []string{"reference-only", "raw-only", "alert(1)"} {
				if strings.Contains(body, s) != include {
					t.Fatalf("%s include=%t: %s", format, include, s)
				}
			}
			if format == "csv" {
				rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
				if err != nil || len(rows) != 2 || rows[1][1] != "'@bad" || rows[1][2] != "'"+group || include && rows[1][16] != "'\n+raw-only" {
					t.Fatalf("csv: %v %q", err, rows)
				}
			} else if strings.Contains(body, "<script>") || include && !strings.Contains(body, "&lt;script&gt;") || !strings.HasSuffix(body, "</html>") {
				t.Fatal("unsafe HTML")
			}
		}
	}
	for _, s := range []string{"-1", "=1", "+1", "@a", "\uFEFF  =1", "\t1", "\r1", "\n1", "＝1"} {
		if !strings.HasPrefix(csvField(s), "'") {
			t.Errorf("unescaped %q", s)
		}
	}
	if _, err := Export(run, Filter{}, "pdf", false); err == nil {
		t.Fatal("unexpected format")
	}
}

func TestBenchmarkArchiveReopen(t *testing.T) {
	run, err := Archive()
	if err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		data, err := Export(run, Filter{}, "csv", include)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
		if err != nil || len(rows) != 301 {
			t.Fatalf("csv rows=%d err=%v", len(rows), err)
		}
		for i, r := range run.Results {
			row := rows[i+1]
			if row[1] != r.ModelID || row[11] != "" || row[13] != exportInt(r.CostPico) || include && row[16] != csvField(r.Answer) {
				t.Fatalf("round trip row %d", i)
			}
		}
		page, err := Export(run, Filter{}, "html", include)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Count(page, []byte("<tr>")) != 305 || bytes.Contains(page, []byte("src=")) || bytes.Contains(page, []byte("href=")) || bytes.Contains(page, []byte("ZgotmplZ")) {
			t.Fatal("HTML table or external dependency")
		}
	}
}
