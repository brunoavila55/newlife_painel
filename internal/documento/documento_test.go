package documento

import "testing"

func TestNormalizar(t *testing.T) {
	cases := map[string]string{
		"529.982.247-25":     "52998224725",
		"52998224725":        "52998224725",
		"11.222.333/0001-81": "11222333000181",
		"529.982.247-24":     "",
		"11222333000182":     "",
		"111.111.111-11":     "",
		"abc":                "",
		"":                   "",
	}
	for in, want := range cases {
		got, err := Normalizar(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Normalizar(%q) = %q, %v; esperado %q", in, got, err, want)
		}
	}
}
