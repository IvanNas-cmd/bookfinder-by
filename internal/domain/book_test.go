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
