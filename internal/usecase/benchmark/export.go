package benchmark

import (
	"bytes"
	"encoding/csv"
	"errors"
	"html/template"
	"strconv"
	"strings"
	"unicode"
)

var htmlReport = template.Must(template.New("benchmark").Parse(`<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<title>Сравнение моделей</title>
<style>body{font:16px/1.5 system-ui;margin:3vw}div{overflow:auto}table{border-collapse:collapse;font-variant-numeric:tabular-nums}th,td{border:1px solid #999;padding:.5em;text-align:left;white-space:pre-wrap;overflow-wrap:anywhere;min-width:5em}caption{text-align:left;font-weight:bold}</style></head>
<body><h1>Сравнение моделей</h1>
<p>Версия {{.Version}} · Заданий {{.Tasks}} · Общих {{.CommonTasks}} · С расхождениями {{.MismatchTasks}}</p>
<div><table><caption>По моделям</caption><thead><tr><th>Модель</th><th>Ответов</th><th>Строго</th><th>Мягко</th><th>Формат</th><th>Медиана, мс</th><th>P95, мс</th><th>Известно цен</th><th>Всего, пикоUSD</th><th>За верный, пикоUSD</th></tr></thead>
<tbody>{{range .Models}}<tr><td>{{.ModelID}}</td><td>{{.N}}</td><td>{{.Strict}}</td><td>{{.Mild}}</td><td>{{.Valid}}</td><td>{{if .MedianMS}}{{.MedianMS}}{{else}}—{{end}}</td><td>{{if .P95MS}}{{.P95MS}}{{else}}—{{end}}</td><td>{{.CostKnown}}</td><td>{{if .CostPico}}{{.CostPico}}{{else}}—{{end}}</td><td>{{if .CostCorrectPico}}{{.CostCorrectPico}}{{else}}—{{end}}</td></tr>{{end}}</tbody></table></div>
<div><table><caption>Результаты по заданиям</caption><thead><tr>{{range .Header}}<th>{{.}}</th>{{end}}</tr></thead>
<tbody>{{range .Data}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>{{end}}</tbody></table></div></body></html>`))

func csvField(s string) string {
	trimmed := strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
	if strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n") || strings.IndexAny(trimmed, "=+-@＝＋－＠") == 0 {
		return "'" + s
	}
	return s
}

func exportInt[T int | int64](p *T) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(int64(*p), 10)
}

// Export projects only report columns. Connection details, provider payloads
// and free-form diagnostic strings are never report columns.
func Export(run Run, filter Filter, format string, includeText bool) ([]byte, error) {
	if format != "html" && format != "csv" {
		return nil, errors.New("unsupported benchmark export format")
	}
	report := Evaluate(run, filter)
	header := []string{"taskId", "modelId", "group", "disputed", "common", "valid", "strict", "mild", "error", "input", "output", "firstMs", "totalMs", "costPico"}
	if includeText {
		header = append(header, "prompt", "expected", "answer")
	}
	tasks := make(map[int]Task)
	for _, t := range run.Config.Dataset.Tasks {
		tasks[t.ID] = t
	}
	results := attemptedResults(run)
	data := make([][]string, 0, len(report.Rows))
	for _, v := range report.Rows {
		r := results[responseKey{v.TaskID, v.ModelID}]
		row := []string{
			strconv.Itoa(v.TaskID), v.ModelID, v.Group, strconv.FormatBool(v.Disputed), strconv.FormatBool(v.Common),
			strconv.FormatBool(v.Valid), strconv.FormatBool(v.Strict), strconv.FormatBool(v.Mild), v.Error,
			exportInt(r.Input), exportInt(r.Output), exportInt(r.FirstMS), exportInt(r.TotalMS), exportInt(r.CostPico),
		}
		if includeText {
			t := tasks[v.TaskID]
			row = append(row, t.Prompt, string(t.Answer), r.Answer)
		}
		data = append(data, row)
	}
	var buf bytes.Buffer
	if format == "html" {
		err := htmlReport.Execute(&buf, struct {
			Report
			Header []string
			Data   [][]string
		}{report, header, data})
		if err != nil {
			return nil, err
		}
	} else {
		w := csv.NewWriter(&buf)
		for _, row := range data {
			for i, s := range row {
				row[i] = csvField(s)
			}
		}
		if err := w.WriteAll(append([][]string{header}, data...)); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}
