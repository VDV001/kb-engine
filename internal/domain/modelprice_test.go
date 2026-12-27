package domain_test

import (
	"errors"
	"math"
	"testing"

	"github.com/daniil/kb-engine/internal/domain"
)

func TestCheckedCost(t *testing.T) {
	p, err := domain.ParseModelPricePerToken("0.000000000001", "0.000000000002")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in, out int
		want    int64
		ok      bool
	}{
		{0, 0, 0, true},
		{1, 2, 5, true},
		{-1, 0, 0, false},
		{0, -1, 0, false},
		{math.MaxInt, 0, math.MaxInt64, true},
		{math.MaxInt, 1, 0, false},
		{0, math.MaxInt, 0, false},
	} {
		if got, ok := p.CheckedCost(tc.in, tc.out); got != tc.want || ok != tc.ok {
			t.Errorf("%+v: got %d, %t", tc, got, ok)
		}
	}
	if got, ok := (domain.ModelPrice{}).CheckedCost(math.MaxInt, math.MaxInt); got != 0 || !ok {
		t.Fatal(got, ok)
	}
}

// Цена модели — долларов за токен строкой, как отдает шлюз, или за 1 млн
// токенов, как вводит человек; внутри — пикодоллары, без плавающей точки:
// сумма месяца не накапливает ошибку округления.
func TestModelPrice(t *testing.T) {
	for _, tc := range []struct {
		name          string
		perToken      bool
		in, out       string
		tokIn, tokOut int
		want          int64 // пикодолларов
	}{
		{"шлюз: Haiku 5.5, по миллиону", true, "0.0000001", "0.0000005", 1_000_000, 1_000_000, 600_000_000_000},
		{"человек: те же 0,10 и 0,50 за миллион", false, "0.10", "0.50", 1_000_000, 1_000_000, 600_000_000_000},
		{"запятая вместо точки", false, "0,1", "0,5", 1_000_000, 1_000_000, 600_000_000_000},
		{"один вызов: 5200 на вход, 640 на выход по Sonnet", true, "0.000002", "0.00001", 5200, 640, 16_800_000_000},
		{"бесплатная локальная модель", false, "0", "0", 5200, 640, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parse := domain.ParseModelPricePerMillion
			if tc.perToken {
				parse = domain.ParseModelPricePerToken
			}
			p, err := parse(tc.in, tc.out)
			if err != nil {
				t.Fatal(err)
			}
			if got := p.Cost(tc.tokIn, tc.tokOut); got != tc.want {
				t.Fatalf("Cost = %d, want %d", got, tc.want)
			}
		})
	}
}

// Отрицательная, пустая, не число и точнее пикодоллара за токен — отказ, а не
// тихий ноль: ноль в «Деньгах» читался бы как «бесплатно».
func TestModelPrice_rejects(t *testing.T) {
	for _, tc := range []struct {
		name     string
		perToken bool
		in, out  string
	}{
		{"пусто", false, "", "0.5"},
		{"минус", false, "-0.1", "0.5"},
		{"не число", false, "0.1", "дешево"},
		{"точнее пикодоллара", true, "0.0000000000001", "0"},
		{"два разделителя", false, "0.1.2", "0"},
		{"экспонента", true, "1e-7", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parse := domain.ParseModelPricePerMillion
			if tc.perToken {
				parse = domain.ParseModelPricePerToken
			}
			if _, err := parse(tc.in, tc.out); !errors.Is(err, domain.ErrInvalidModelPrice) {
				t.Fatalf("err = %v, want ErrInvalidModelPrice", err)
			}
		})
	}
}

// За миллион — то, что видит человек в настройках: обратно из пикодолларов.
func TestModelPrice_perMillion(t *testing.T) {
	p, err := domain.ParseModelPricePerToken("0.0000001", "0.0000005")
	if err != nil {
		t.Fatal(err)
	}
	if in, out := p.PerMillion(); in != "0.1" || out != "0.5" {
		t.Fatalf("PerMillion = %q, %q", in, out)
	}
}

// Цена вызова, как ее шлюз кладет в providerMetadata.gateway.cost — доллары
// строкой; внутри — пикодоллары, как у цен моделей.
func TestParseDollars(t *testing.T) {
	for in, want := range map[string]int64{"0.00009625": 96_250_000, "0.000335": 335_000_000, "0": 0, "1.5": 1_500_000_000_000} {
		if got, err := domain.ParseDollars(in); err != nil || got != want {
			t.Errorf("%q = %d, %v; ждали %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "-0.1", "1e-5", "0.0000000000001", "дешево"} {
		if _, err := domain.ParseDollars(bad); !errors.Is(err, domain.ErrInvalidModelPrice) {
			t.Errorf("%q принят (%v)", bad, err)
		}
	}
}
