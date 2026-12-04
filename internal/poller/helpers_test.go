package poller

import "testing"

func TestMetricsSnapshot_ReflectsCounters(t *testing.T) {
	p := mkPoller(t, &fakeFetcher{})
	p.Metrics.TicksTotal.Add(3)
	p.Metrics.FetchesTotal.Add(5)
	p.Metrics.FetchesErrored.Add(1)
	p.Metrics.NewArticlesTotal.Add(7)
	p.Metrics.SummariesTotal.Add(2)
	p.Metrics.SummariesErrored.Add(4)

	got := p.MetricsSnapshot()
	want := map[string]int64{
		"ticks_total": 3, "fetches_total": 5, "fetches_errored": 1,
		"new_articles_total": 7, "summaries_total": 2, "summaries_errored": 4,
		"summary_queue_depth": 0,
	}
	if len(got) != len(want) {
		t.Fatalf("snapshot = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d", k, got[k], v)
		}
	}
	if !p.EnqueueSummary(42) {
		t.Fatal("enqueue failed")
	}
	if d := p.MetricsSnapshot()["summary_queue_depth"]; d != 1 {
		t.Errorf("queue depth after enqueue = %d, want 1", d)
	}
}

func TestParagraphizePlain(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty", "", ""},
		{"blank chunks dropped", "\n\n  \n\n", ""},
		{"two paragraphs", "First para.\n\nSecond para.", "<p>First para.</p><p>Second para.</p>"},
		{"single newline becomes br", "line one\nline two", "<p>line one<br>line two</p>"},
		{"trimmed", "  padded  \n\n", "<p>padded</p>"},
		{"escaped", `<script>alert("x")</script> & co`, `<p>&lt;script&gt;alert("x")&lt;/script&gt; &amp; co</p>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := paragraphizePlain(tc.in); got != tc.want {
				t.Errorf("paragraphizePlain(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestHTMLEscape(t *testing.T) {
	// & must be escaped first or the entities it introduces get double-escaped.
	if got := htmlEscape("a<b>&c&lt;"); got != "a&lt;b&gt;&amp;c&amp;lt;" {
		t.Errorf("htmlEscape = %q", got)
	}
}
