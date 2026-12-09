package tablefile_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/tablefile"
	"golang.org/x/text/encoding/charmap"
)

func TestCSVQuotedForeignDelimiterRemainsCellData(t *testing.T) {
	cases := []struct {
		name, body, wantNote string
		lastLine             int
	}{
		{
			name:     "comma",
			body:     "Артикул,Себестоимость,Комментарий\nfixture-1,125,\"Пометка; склад\"\nfixture-2,200,Обычно\n",
			wantNote: "Пометка; склад",
			lastLine: 3,
		},
		{
			name:     "semicolon with multiline note",
			body:     "Артикул;Себестоимость;Комментарий\nfixture-1;125;\"Метка\tсклад\nстрока 2\"\nfixture-2;200;Обычно\n",
			wantNote: "Метка\tсклад\nстрока 2",
			lastLine: 4,
		},
		{
			name:     "multiline note resembles a semicolon table",
			body:     "Артикул,Себестоимость,Комментарий\nfixture-1,125,\"Начало \"\"заметки\"\"\na;b;c\nd;e;f\ng;h;i\nj;k;l\nконец\"\nfixture-2,200,Обычно\n",
			wantNote: "Начало \"заметки\"\na;b;c\nd;e;f\ng;h;i\nj;k;l\nконец",
			lastLine: 8,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "fixture.csv")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			want := [][]string{
				{"Артикул", "Себестоимость", "Комментарий"},
				{"fixture-1", "125", tc.wantNote},
				{"fixture-2", "200", "Обычно"},
			}
			got, lines, err := tablefile.ReadWithLines(path)
			if err != nil || !equal(got, want) {
				t.Errorf("ReadWithLines = %q, lines %v, error %v; want %q", got, lines, err, want)
			}
			if got := collect(t, path); !equal(got, want) {
				t.Errorf("Rows = %q; want %q", got, want)
			}
			if wantLines := []int{1, 2, tc.lastLine}; !slices.Equal(lines, wantLines) {
				t.Errorf("line positions = %v; want %v", lines, wantLines)
			}
		})
	}
}

func TestCSVLegacySemicolonReportsStillRead(t *testing.T) {
	cases := []struct {
		name string
		body string
		want [][]string
	}{
		{
			name: "bare quotes after a comma in the report title",
			body: "Отчёт, март\nНомер;Название\" склада\n1;Склад\" Б\n",
			want: [][]string{{"Отчёт, март"}, {"Номер", "Название\" склада"}, {"1", "Склад\" Б"}},
		},
		{
			name: "decimal commas and optional comment",
			body: "Артикул;Себестоимость;Комментарий\nA;12,50\nB;13,50\nC;14,50;ok\nD;15,50;ok\n",
			want: [][]string{{"Артикул", "Себестоимость", "Комментарий"}, {"A", "12,50"}, {"B", "13,50"}, {"C", "14,50", "ok"}, {"D", "15,50", "ok"}},
		},
		{
			name: "decimal commas after a wider report title",
			body: "Отчёт, март, склад №1\nАртикул;Себестоимость\nA;12,50\nB;13,50\n",
			want: [][]string{{"Отчёт, март, склад №1"}, {"Артикул", "Себестоимость"}, {"A", "12,50"}, {"B", "13,50"}},
		},
		{
			name: "decimal commas after a report title with an optional comment column",
			body: "Отчёт, март\nАртикул;Себестоимость;Комментарий\nA;12,50;ok\nB;13,50\n",
			want: [][]string{{"Отчёт, март"}, {"Артикул", "Себестоимость", "Комментарий"}, {"A", "12,50", "ok"}, {"B", "13,50"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "legacy.csv")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := tablefile.Read(path)
			if err != nil || !equal(got, tc.want) {
				t.Errorf("Read = %q, error %v; want %q", got, err, tc.want)
			}
			if got := collect(t, path); !equal(got, tc.want) {
				t.Errorf("Rows = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestCSVWindows1251UsesSameProbeInBothReaders(t *testing.T) {
	prologue := strings.Repeat("я", 40_000)
	body := prologue + "\nАртикул;Себестоимость\nfixture-1;125\n"
	encoded, err := charmap.Windows1251.NewEncoder().String(body)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fixture.csv")
	if err := os.WriteFile(path, []byte(encoded), 0o600); err != nil {
		t.Fatal(err)
	}

	want := [][]string{{prologue}, {"Артикул", "Себестоимость"}, {"fixture-1", "125"}}
	got, lines, err := tablefile.ReadWithLines(path)
	if err != nil || !equal(got, want) || !slices.Equal(lines, []int{1, 2, 3}) {
		t.Errorf("ReadWithLines failed to find the table after the prologue: lines %v, error %v", lines, err)
	}
	if got := collect(t, path); !equal(got, want) {
		t.Error("Rows failed to find the table after the prologue")
	}
}
