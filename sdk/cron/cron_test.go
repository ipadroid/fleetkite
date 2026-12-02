package cron

import (
	"errors"
	"testing"
	"time"
)

func TestParseValidation(t *testing.T) {
	valid := []string{
		"* * * * *",
		"*/5 * * * *",
		"0 * * * *",
		"0 0 * * *",
		"0 0 * * 0",
		"0 0 * * 7",
		"15 2 1,15 * 1-5",
		"0-30/10 8-18/2 1-7 1,6,12 0,6",
		"  5   12   *   *   1-5  ",
	}
	for _, expr := range valid {
		if _, err := Parse(expr); err != nil {
			t.Fatalf("expected valid expression %q, got error: %v", expr, err)
		}
	}

	invalid := []string{
		"",
		"   ",
		"* * * *",
		"0 * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 0 *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"1-10/0 * * * *",
		"10-5 * * * *",
		"1,,2 * * * *",
		",1 * * * *",
		"1, * * * *",
		"1/2 * * * *",
		"abc * * * *",
		"-1 * * * *",
		"1- * * * *",
		"1/2/3 * * * *",
	}
	for _, expr := range invalid {
		if _, err := Parse(expr); err == nil {
			t.Fatalf("expected invalid expression %q to fail", expr)
		} else if !errors.Is(err, ErrInvalidExpression) {
			t.Fatalf("expected ErrInvalidExpression for %q, got %v", expr, err)
		}
	}
}

func TestNextBasicAndAlignment(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	base := time.Date(2026, 3, 15, 10, 30, 45, 500, loc)

	sched, err := Parse("*/15 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	next, err := sched.Next(base)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 3, 15, 10, 45, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next, want)
	}

	// 若恰好落在触发整分钟上，必须返回严格晚于它的下一轮。
	next2, err := sched.Next(want)
	if err != nil {
		t.Fatal(err)
	}
	want2 := time.Date(2026, 3, 15, 11, 0, 0, 0, loc)
	if !next2.Equal(want2) {
		t.Fatalf("got %v, want %v", next2, want2)
	}
}

func TestNextVixieDomDowSemantics(t *testing.T) {
	loc := time.UTC
	// 2026-03-15 为周日；2026-03-16 为周一。
	base := time.Date(2026, 3, 14, 23, 59, 0, 0, loc)

	// 1) dom 和 dow 均非 * 时，两者满足其一即可（15 日或周一）。
	sched, err := Parse("0 9 20 * 1")
	if err != nil {
		t.Fatal(err)
	}
	runs, err := NextN(sched.String(), base, 2)
	if err != nil {
		t.Fatal(err)
	}
	want1 := time.Date(2026, 3, 16, 9, 0, 0, 0, loc) // 周一
	want2 := time.Date(2026, 3, 20, 9, 0, 0, 0, loc) // 20 日
	if !runs[0].Equal(want1) || !runs[1].Equal(want2) {
		t.Fatalf("unexpected Vixie OR runs: got %v, want [%v, %v]", runs, want1, want2)
	}

	// 2) 仅约束 dow=7（等价于周日 0）
	sunSched, err := Parse("0 8 * * 7")
	if err != nil {
		t.Fatal(err)
	}
	sunNext, err := sunSched.Next(base)
	if err != nil {
		t.Fatal(err)
	}
	wantSun := time.Date(2026, 3, 15, 8, 0, 0, 0, loc)
	if !sunNext.Equal(wantSun) {
		t.Fatalf("dow=7 got %v, want %v", sunNext, wantSun)
	}
}

func TestNextImpossibleDateStopsSafely(t *testing.T) {
	sched, err := Parse("0 0 30 2 *")
	if err != nil {
		t.Fatal(err)
	}
	_, err = sched.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if !errors.Is(err, ErrNoNextRun) {
		t.Fatalf("expected ErrNoNextRun for Feb 30, got %v", err)
	}
}

func TestNextLeapYear(t *testing.T) {
	sched, err := Parse("0 0 29 2 *")
	if err != nil {
		t.Fatal(err)
	}
	next, err := sched.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next, want)
	}
}

func TestNextNLimits(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	runs, err := NextN("* * * * *", base, 0)
	if err != nil || len(runs) != 5 {
		t.Fatalf("expected default 5 runs, got %d err=%v", len(runs), err)
	}
	runs2, err := NextN("* * * * *", base, 50)
	if err != nil || len(runs2) != 20 {
		t.Fatalf("expected capped 20 runs, got %d err=%v", len(runs2), err)
	}
}

func TestIntervalToCron(t *testing.T) {
	cases := []struct {
		interval int64
		want     string
	}{
		{60, "* * * * *"},
		{90, "*/2 * * * *"},
		{300, "*/5 * * * *"},
		{3600, "0 * * * *"},
		{7200, "0 */2 * * *"},
		{86400, "0 0 * * *"},
		{172800, "0 0 */2 * *"},
		{604800, "0 0 * * 0"},
	}
	for _, tc := range cases {
		got := IntervalToCron(tc.interval)
		if got != tc.want {
			t.Fatalf("IntervalToCron(%d) = %q, want %q", tc.interval, got, tc.want)
		}
		if _, err := Parse(got); err != nil {
			t.Fatalf("IntervalToCron(%d) = %q failed Parse: %v", tc.interval, got, err)
		}
	}
}
