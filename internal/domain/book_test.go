package domain

import "testing"

func TestComputeMatch_YoAndApostropheNormalization(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		title    string
		author   string
		wantRel  bool
		wantExct bool
	}{
		{
			name:     "yo in query matches ye in title",
			query:    "Мёртвые души",
			title:    "Мертвые души",
			author:   "Н. В. Гоголь",
			wantRel:  true,
			wantExct: true,
		},
		{
			name:     "ye in query matches yo in title",
			query:    "Мертвые души",
			title:    "Мёртвые души",
			author:   "Н. В. Гоголь",
			wantRel:  true,
			wantExct: true,
		},
		{
			name:    "yo in author query matches ye in author",
			query:   "Фёдор Достоевский Идиот",
			title:   "Идиот",
			author:  "Федор Достоевский",
			wantRel: true,
		},
		{
			name:     "ascii apostrophe matches curly apostrophe",
			query:    "Philosopher's Stone",
			title:    "Harry Potter and the Philosopher’s Stone",
			author:   "J.K. Rowling",
			wantRel:  true,
			wantExct: true,
		},
		{
			name:    "irrelevant book remains rejected",
			query:   "Мёртвые души",
			title:   "Война и мир",
			author:  "Лев Толстой",
			wantRel: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := ComputeMatch(tc.query, tc.title, tc.author)
			if m.IsRelevant() != tc.wantRel {
				t.Fatalf("ComputeMatch(%q, %q, %q).IsRelevant() = %v, want %v (stats=%+v)",
					tc.query, tc.title, tc.author, m.IsRelevant(), tc.wantRel, m)
			}
			if tc.wantExct && !m.ExactPhrase {
				t.Fatalf("expected ExactPhrase=true for %q vs %q", tc.query, tc.title)
			}
		})
	}
}

func TestComputeMatch_TypoToleranceAndStrictNoiseRejection(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		title      string
		author     string
		wantRel    bool
		wantStrict bool
	}{
		{
			name:       "Dostoevsky Idiot double typo matches book",
			query:      "Достаевский Идеот",
			title:      "Эксклюзивная Классика. Идиот. Федор Достоевский",
			wantRel:    true,
			wantStrict: true,
		},
		{
			name:       "Dostoevsky Idiot double typo matches author metadata",
			query:      "Достаевский Идеот",
			title:      "Идиот",
			author:     "Федор Достоевский",
			wantRel:    true,
			wantStrict: true,
		},
		{
			name:       "Dostoevsky genitive typo matches",
			query:      "Достаевского Идеот",
			title:      "Идиот. Федор Достоевский",
			wantRel:    true,
			wantStrict: true,
		},
		{
			name:       "Dostoevsky Idiot rejects Crime and Punishment",
			query:      "Достаевский Идеот",
			title:      "Преступление и наказание",
			author:     "Федор Достоевский",
			wantRel:    false,
			wantStrict: false,
		},
		{
			name:       "Garri Poter matches Harry Potter RU",
			query:      "Гарри Потер",
			title:      "Гарри Поттер и Дары Смерти",
			wantRel:    true,
			wantStrict: true,
		},
		{
			name:       "Garri Poter rejects Peter Pan Barrie",
			query:      "Гарри Потер",
			title:      "Питер Пэн Барри Дж.М.",
			wantRel:    false,
			wantStrict: false,
		},
		{
			name:       "Master i Margorita matches Master and Margarita",
			query:      "Мастер и Маргорита",
			title:      "Мастер и Маргарита",
			author:     "Михаил Булгаков",
			wantRel:    true,
			wantStrict: true,
		},
		{
			name:       "Master i Margarita rejects Master Johann Wacht under strict",
			query:      "Мастер и Маргарита",
			title:      "Мастер Иоганн Вахт (Гофман; Бекетова)",
			wantRel:    true,
			wantStrict: false,
		},
		{
			name:       "Harry Poter matches Harry Potter EN",
			query:      "Harry Poter",
			title:      "Harry Potter and the Philosopher's Stone",
			author:     "J.K. Rowling",
			wantRel:    true,
			wantStrict: true,
		},
		{
			name:       "Harry Poter rejects Dirty Harry under strict",
			query:      "Harry Poter",
			title:      "Dirty Harry",
			wantRel:    true,
			wantStrict: false,
		},
		{
			name:       "1984 rejects 1985",
			query:      "1984",
			title:      "1985",
			wantRel:    false,
			wantStrict: false,
		},
		{
			name:       "short word length<=4 rejects fuzzy",
			query:      "мир",
			title:      "тир",
			wantRel:    false,
			wantStrict: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := ComputeMatch(tc.query, tc.title, tc.author)
			if m.IsRelevant() != tc.wantRel {
				t.Fatalf("IsRelevant() = %v, want %v (stats=%+v)", m.IsRelevant(), tc.wantRel, m)
			}
			if m.IsRelevantStrict() != tc.wantStrict {
				t.Fatalf("IsRelevantStrict() = %v, want %v (stats=%+v)", m.IsRelevantStrict(), tc.wantStrict, m)
			}
		})
	}

	exactScore := ComputeMatch("Гарри Поттер", "Гарри Поттер и Дары Смерти", "").Score()
	fuzzyScore := ComputeMatch("Гарри Потер", "Гарри Поттер и Дары Смерти", "").Score()
	if exactScore <= fuzzyScore {
		t.Fatalf("expected exact match score (%d) > fuzzy match score (%d)", exactScore, fuzzyScore)
	}
}

func TestTransliterationAndFallbackQuery(t *testing.T) {
	if got := TransliterateLatinToCyrillic("Dostoevsky Idiot"); got != "достоевский идиот" {
		t.Fatalf("TransliterateLatinToCyrillic = %q, want %q", got, "достоевский идиот")
	}

	fb, matchWithFB := BuildFallbackQuery("Dostoevsky Idiot")
	if fb != "достоевский идиот" || !matchWithFB {
		t.Fatalf("BuildFallbackQuery(Dostoevsky Idiot) = (%q, %v), want (%q, true)", fb, matchWithFB, "достоевский идиот")
	}

	fb2, matchWithFB2 := BuildFallbackQuery("Harry Poter")
	if fb2 != "harry" || matchWithFB2 {
		t.Fatalf("BuildFallbackQuery(Harry Poter) = (%q, %v), want (%q, false)", fb2, matchWithFB2, "harry")
	}

	fb3, matchWithFB3 := BuildFallbackQuery("преступление наказание")
	if fb3 != "преступление" || matchWithFB3 {
		t.Fatalf("BuildFallbackQuery(преступление наказание) = (%q, %v), want (%q, false)", fb3, matchWithFB3, "преступление")
	}

	if LooksLikeRussianTranslit("Grokking Algorithms") || LooksLikeRussianTranslit("Pride and Prejudice") {
		t.Fatalf("English queries must not trigger Russian transliteration")
	}
}
