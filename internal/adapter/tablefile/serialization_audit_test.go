package tablefile_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/daniil/kb-engine/internal/adapter/tablefile"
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

func TestCSVLegacyBareQuotesStillRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.csv")
	body := "Номер;Название\" склада\n1;Склад\" Б\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"Номер", "Название\" склада"}, {"1", "Склад\" Б"}}
	got, err := tablefile.Read(path)
	if err != nil || !equal(got, want) {
		t.Errorf("Read = %q, error %v; want %q", got, err, want)
	}
	if got := collect(t, path); !equal(got, want) {
		t.Errorf("Rows = %q; want %q", got, want)
	}
}
