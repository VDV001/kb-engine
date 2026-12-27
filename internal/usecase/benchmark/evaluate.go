package benchmark

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Filter selects a category and the disputed-task slice.
type Filter struct {
	Group           string `json:"group"`
	ExcludeDisputed bool   `json:"excludeDisputed"`
}

// Report contains all attempted results and the shared comparison slice.
type Report struct {
	DatasetID     string    `json:"datasetId"`
	Version       int       `json:"version"`
	Hash          string    `json:"hash"`
	Tasks         int       `json:"tasks"`
	CommonTasks   int       `json:"commonTasks"`
	MismatchTasks int       `json:"mismatchTasks"`
	Comparable    bool      `json:"comparable"`
	Models        []Metrics `json:"models"`
	CommonModels  []Metrics `json:"commonModels"`
	Rows          []Verdict `json:"rows"`
}

// Verdict is the independent grade for one recorded answer.
type Verdict struct {
	TaskID   int    `json:"taskId"`
	ModelID  string `json:"modelId"`
	Group    string `json:"group"`
	Disputed bool   `json:"disputed"`
	Common   bool   `json:"common"`
	Valid    bool   `json:"valid"`
	Strict   bool   `json:"strict"`
	Mild     bool   `json:"mild"`
	Error    string `json:"error"`
}

// Metrics summarize an explicitly specified group of attempted results.
type Metrics struct {
	ModelID         string         `json:"modelId"`
	N               int            `json:"n"`
	Valid           int            `json:"valid"`
	Strict          int            `json:"strict"`
	Mild            int            `json:"mild"`
	Accuracy        *float64       `json:"accuracy"`
	FormatRate      *float64       `json:"formatRate"`
	Errors          map[string]int `json:"errors"`
	Input           int64          `json:"input"`
	Output          int64          `json:"output"`
	InputKnown      int            `json:"inputKnown"`
	OutputKnown     int            `json:"outputKnown"`
	KnownPico       int64          `json:"knownPico"`
	CostKnown       int            `json:"costKnown"`
	CostPico        *int64         `json:"costPico"`
	CostCorrectPico *int64         `json:"costCorrectPico"`
	Timed           int            `json:"timed"`
	MedianMS        *float64       `json:"medianMs"`
	P95MS           *int64         `json:"p95Ms"`
	FirstTimed      int            `json:"firstTimed"`
	FirstMedianMS   *float64       `json:"firstMedianMs"`
	FirstP95MS      *int64         `json:"firstP95Ms"`
}

type sample struct {
	Metrics
	total, first []int64
	overflow     bool
}

func (s *sample) add(v Verdict, r Result) {
	s.N++
	if v.Valid {
		s.Valid++
	}
	if v.Strict {
		s.Strict++
	} else {
		s.Errors[v.Error]++
	}
	if v.Mild {
		s.Mild++
	}
	if r.Input != nil {
		s.Input += int64(*r.Input)
		s.InputKnown++
	}
	if r.Output != nil {
		s.Output += int64(*r.Output)
		s.OutputKnown++
	}
	if r.CostPico != nil && *r.CostPico >= 0 {
		s.CostKnown++
		if *r.CostPico > math.MaxInt64-s.KnownPico {
			s.overflow = true
		} else {
			s.KnownPico += *r.CostPico
		}
	}
	if r.State == Completed {
		if r.TotalMS != nil {
			s.total = append(s.total, *r.TotalMS)
		}
		if r.FirstMS != nil {
			s.first = append(s.first, *r.FirstMS)
		}
	}
}

func latency(ms []int64) (*float64, *int64) {
	n := len(ms)
	if n == 0 {
		return nil, nil
	}
	slices.Sort(ms)
	return new(float64(ms[(n-1)/2])/2 + float64(ms[n/2])/2), new(ms[n-1-n/20])
}

func (s *sample) summary() Metrics {
	if s.N > 0 {
		s.Accuracy = new(float64(s.Strict) / float64(s.N))
		s.FormatRate = new(float64(s.Valid) / float64(s.N))
		if s.CostKnown == s.N && !s.overflow {
			s.CostPico = new(s.KnownPico)
			if s.Strict > 0 {
				// Round once after including every paid error.
				n := int64(s.Strict)
				price := s.KnownPico / n
				if s.KnownPico%n >= (n+1)/2 {
					price++
				}
				s.CostCorrectPico = &price
			}
		}
	}
	s.Timed = len(s.total)
	s.FirstTimed = len(s.first)
	s.MedianMS, s.P95MS = latency(s.total)
	s.FirstMedianMS, s.FirstP95MS = latency(s.first)
	return s.Metrics
}

type responseKey struct {
	task  int
	model string
}

func attemptedResults(run Run) map[responseKey]Result {
	results := make(map[responseKey]Result)
	for _, r := range run.Results {
		switch r.State {
		case Completed, Failed, Unknown:
			results[responseKey{r.TaskID, r.ModelID}] = r
		}
	}
	return results
}

// Evaluate uses only this run's dataset snapshot. CommonModels is the
// intersection of attempted task IDs, in the same order as Models.
func Evaluate(run Run, filter Filter) Report {
	d := run.Config.Dataset
	report := Report{
		DatasetID: d.ID, Version: d.Version, Hash: d.Hash,
		Rows: []Verdict{}, Models: []Metrics{}, CommonModels: []Metrics{},
	}
	results := attemptedResults(run)
	models := run.Config.Models
	all, shared := make([]sample, len(models)), make([]sample, len(models))
	report.Comparable = len(models) > 1
	for i, m := range models {
		all[i].Metrics = Metrics{ModelID: m.ID, Errors: map[string]int{}}
		shared[i].Metrics = Metrics{ModelID: m.ID, Errors: map[string]int{}}
		if m.Reasoning != models[0].Reasoning || m.MaxTokens != models[0].MaxTokens || m.Routing != models[0].Routing {
			report.Comparable = false
		}
	}
	for _, task := range d.Tasks {
		if (filter.Group != "" && task.Group != filter.Group) || (filter.ExcludeDisputed && task.Disputed != "") {
			continue
		}
		report.addTask(task, models, results, all, shared)
	}
	report.Comparable = report.Comparable && report.CommonTasks > 0
	for i := range models {
		report.Models = append(report.Models, all[i].summary())
		report.CommonModels = append(report.CommonModels, shared[i].summary())
	}
	return report
}

func (r *Report) addTask(task Task, models []Model, results map[responseKey]Result, all, shared []sample) {
	r.Tasks++
	start := len(r.Rows)
	mismatch := false
	for i, m := range models {
		row, ok := results[responseKey{task.ID, m.ID}]
		if !ok {
			continue
		}
		v := grade(row, m, task)
		all[i].add(v, row)
		r.Rows = append(r.Rows, v)
		mismatch = mismatch || !v.Strict
	}
	if mismatch {
		r.MismatchTasks++
	}
	if len(models) > 0 && len(r.Rows)-start == len(models) {
		r.CommonTasks++
		for i, v := range r.Rows[start:] {
			r.Rows[start+i].Common = true
			shared[i].add(v, results[responseKey{task.ID, v.ModelID}])
		}
	}
}

// Mild grading permits a decimal string only for the top-level numeric answer.
var numericString = regexp.MustCompile(`^-?[0-9]+(?:\.[0-9]+)?$`)
var fence = regexp.MustCompile("(?i)^```(?:json)?\\s*")

// Avoid rounding distinct large integers to the same float64. json/v2 rejects
// repeated names at every depth, including equivalent escaped spellings.
var exactNumbers = json.WithUnmarshalers(json.UnmarshalFromFunc(func(dec *jsontext.Decoder, v *any) error {
	if dec.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	number, ok := comparisonNumber(string(raw))
	if !ok {
		return errors.New("invalid number")
	}
	*v = number
	return nil
}))

func comparisonNumber(raw string) (*big.Rat, bool) {
	if len(raw) > 512 {
		return nil, false
	}
	if _, exponent, found := strings.Cut(strings.ToLower(raw), "e"); found {
		n, err := strconv.Atoi(exponent)
		if err != nil || n < -4096 || n > 4096 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(raw)
}

func checkAnswer(raw string, expected jsontext.Value) (bool, bool, string) {
	if strings.TrimSpace(raw) == "" {
		return false, false, "empty"
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj, exactNumbers); err != nil {
		if errors.Is(err, jsontext.ErrDuplicateName) {
			return false, false, "duplicate"
		}
		return false, false, "invalid_json"
	}
	got, present := obj["answer"]
	if !present {
		return false, false, "missing"
	}
	if len(obj) != 1 {
		return false, false, "extra"
	}
	var want any
	if len(expected) == 0 || json.Unmarshal(expected, &want, exactNumbers) != nil {
		return false, false, "reference"
	}
	return compareAnswer(got, want)
}

func compareAnswer(got, want any) (bool, bool, string) {
	if number, ok := want.(*big.Rat); ok {
		if str, ok := got.(string); ok && numericString.MatchString(str) {
			n, valid := comparisonNumber(str)
			return true, valid && n.Cmp(number) == 0, "type"
		}
	}
	if reflect.TypeOf(got) != reflect.TypeOf(want) {
		return true, false, "type"
	}
	if !reflect.DeepEqual(got, want) {
		return true, false, "content"
	}
	return true, true, ""
}

func grade(r Result, m Model, t Task) Verdict {
	v := Verdict{TaskID: t.ID, ModelID: m.ID, Group: t.Group, Disputed: t.Disputed != ""}
	raw := r.Answer
	trimmed := strings.TrimSpace(raw)
	fenced := strings.HasPrefix(trimmed, "```") && strings.HasSuffix(trimmed, "```") && len(trimmed) >= 6
	if fenced {
		raw = fence.ReplaceAllString(strings.TrimSuffix(trimmed, "```"), "")
	}
	v.Valid, v.Mild, v.Error = checkAnswer(raw, t.Answer)
	if fenced {
		v.Valid = false
		v.Error = "markdown"
	}
	switch {
	case r.StatusCode != 0 && r.StatusCode != 200:
		v.Error = "transport"
	case r.ResponseModel != "" && r.ResponseModel != m.Model:
		v.Error = "model"
	case r.Finish == "length":
		v.Error = "length"
	case r.State != Completed:
		v.Error = "transport"
	default:
		v.Strict = v.Error == ""
		return v
	}
	v.Mild = false
	return v
}
