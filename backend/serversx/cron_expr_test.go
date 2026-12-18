package serversx

import (
	"testing"
	"time"
)

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return tm
}

func TestParseCronExprErrors(t *testing.T) {
	bad := []string{
		"",
		"* * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"abc * * * *",
		"5-1 * * * *",
		"@every",
		"@every abc",
		"@every -5s",
		"* * * * * *",
	}
	for _, s := range bad {
		if _, err := parseCronExpr(s); err == nil {
			t.Errorf("期望 %q 解析失败", s)
		}
	}
}

func TestParseCronExprAliases(t *testing.T) {
	base := mustTime(t, "2026-12-18 10:30:00")
	cases := []struct {
		spec string
		want string
	}{
		{"@hourly", "2026-12-18 11:00:00"},
		{"@daily", "2026-12-19 00:00:00"},
		{"@midnight", "2026-12-19 00:00:00"},
		{"@monthly", "2027-01-01 00:00:00"},
		{"@yearly", "2027-01-01 00:00:00"},
		{"0 0 * * 0", "2026-12-20 00:00:00"}, // 周日
	}
	for _, c := range cases {
		e, err := parseCronExpr(c.spec)
		if err != nil {
			t.Fatalf("%q 解析失败: %v", c.spec, err)
		}
		got := e.next(base)
		if got.Format("2006-01-02 15:04:05") != c.want {
			t.Errorf("%q next(%s) = %s, 期望 %s", c.spec, base.Format("2006-01-02 15:04:05"), got.Format("2006-01-02 15:04:05"), c.want)
		}
	}
}

func TestCronNextBasic(t *testing.T) {
	base := mustTime(t, "2026-12-18 10:30:15")
	cases := []struct {
		spec string
		want string
	}{
		{"*/15 * * * *", "2026-12-18 10:45:00"},
		{"* * * * *", "2026-12-18 10:31:00"},
		{"5 12 * * *", "2026-12-18 12:05:00"},
		{"0 9 * * *", "2026-12-19 09:00:00"},
		{"30 10 1 * *", "2027-01-01 10:30:00"},
		{"0 0 29 2 *", "2028-02-29 00:00:00"},
		{"15,45 * * * *", "2026-12-18 10:45:00"},
	}
	for _, c := range cases {
		e, err := parseCronExpr(c.spec)
		if err != nil {
			t.Fatalf("%q 解析失败: %v", c.spec, err)
		}
		got := e.next(base)
		if got.Format("2006-01-02 15:04:05") != c.want {
			t.Errorf("%q next = %s, 期望 %s", c.spec, got.Format("2006-01-02 15:04:05"), c.want)
		}
	}
}

func TestCronNextDayOfWeek(t *testing.T) {
	// 2026-12-18 是周五, 工作日 9 点下次应为 12-21 周一 09:00
	base := mustTime(t, "2026-12-18 10:00:00")
	e, err := parseCronExpr("0 9 * * 1-5")
	if err != nil {
		t.Fatal(err)
	}
	got := e.next(base)
	if want := "2026-12-21 09:00:00"; got.Format("2006-01-02 15:04:05") != want {
		t.Errorf("got %s, 期望 %s", got.Format("2006-01-02 15:04:05"), want)
	}
}

func TestCronNextDomOrDow(t *testing.T) {
	// 日与周同时受限时按 Vixie 规则取或: 每 15 日 或 每周一 0 点
	base := mustTime(t, "2026-12-18 12:00:00") // 周五
	e, err := parseCronExpr("0 0 15 * 1")
	if err != nil {
		t.Fatal(err)
	}
	got := e.next(base)
	// 最近的周一 12-21 早于 15 日(2027-01-15 为周五, 但 1-4 周一更早: 2027-01-04 周一)
	if want := "2026-12-21 00:00:00"; got.Format("2006-01-02 15:04:05") != want {
		t.Errorf("got %s, 期望 %s", got.Format("2006-01-02 15:04:05"), want)
	}
	// 只看日: 12-15 已过, 应到 2027-01-15
	e2, _ := parseCronExpr("0 0 15 * *")
	if got2 := e2.next(base); got2.Format("2006-01-02 15:04:05") != "2027-01-15 00:00:00" {
		t.Errorf("got %s", got2.Format("2006-01-02 15:04:05"))
	}
}

func TestCronNextEvery(t *testing.T) {
	base := mustTime(t, "2026-12-18 10:30:15")
	e, err := parseCronExpr("@every 30s")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.next(base); !got.Equal(base.Add(30 * time.Second)) {
		t.Errorf("@every 30s next = %v", got)
	}
}
