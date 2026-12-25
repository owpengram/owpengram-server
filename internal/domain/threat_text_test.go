package domain

import "testing"

func TestMatchDoxxingThreat(t *testing.T) {
	hits := []string{
		"я тебя задокшу, понял?",
		"Тебя ДОКСНУТЬ как нефиг",
		"пробью тебя по базам",
		"солью твои данные в сеть",
		"я знаю, где ты живёшь",
		"проб’ю тебе адресу",
		"зіллю твої дані всім",
		"знайду де ти живеш",
		"I will dox you",
		"gonna doxx this guy",
		"I know where you live",
		"we'll leak your address",
		"тебя деанонят завтра",
	}
	for _, text := range hits {
		if _, ok := MatchDoxxingThreat(text); !ok {
			t.Errorf("want a match: %q", text)
		}
	}
	misses := []string{
		"парадокс времени",
		"ортодоксальный подход",
		"доксициклин по рецепту",
		"paradox and orthodox",
		"take doxycycline twice a day",
		"солью воду из кастрюли",
		"где ты живешь? в Киеве?",
		"пробки на дороге",
		"",
	}
	for _, text := range misses {
		if p, ok := MatchDoxxingThreat(text); ok {
			t.Errorf("no match expected for %q, got %q", text, p)
		}
	}
}
