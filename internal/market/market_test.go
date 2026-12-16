package market

import "testing"

func TestParseBarsSkipsInterpolated(t *testing.T) {
	raw := []byte(`{"data":{"results":[{"symbol":"AAA","bars":[
		{"begins_at":"2026-01-05T00:00:00Z","open_price":"10","high_price":"11","low_price":"9","close_price":"10.5","volume":100},
		{"begins_at":"2026-01-02T00:00:00Z","open_price":"9","high_price":"10","low_price":"8","close_price":"9.5","volume":100},
		{"begins_at":"2026-01-06T00:00:00Z","open_price":"10","high_price":"11","low_price":"9","close_price":"10","interpolated":true}]}]}}`)
	got, err := parseBars(raw)
	if err != nil {
		t.Fatal(err)
	}
	b := got["AAA"]
	if len(b) != 2 || b[0].Date != "2026-01-02" || b[1].Close != 10.5 {
		t.Fatalf("bars = %+v", b)
	}
}

func TestValidate(t *testing.T) {
	good := []Bar{{Date: "2026-01-02", Open: 1, High: 2, Low: 1, Close: 1.5}}
	bad := []Bar{{Date: "2026-01-02", Open: 1, High: 2, Low: -1, Close: 1.5}}
	if v := Validate(map[string][]Bar{"A": good}); len(v) != 0 {
		t.Fatalf("good bars flagged: %v", v)
	}
	if v := Validate(map[string][]Bar{"A": good, "B": bad}); len(v) != 1 {
		t.Fatalf("negative low not flagged: %v", v)
	}
}

func TestParseEarnings(t *testing.T) {
	raw := []byte(`{"data":{"results":[
		{"eps":{"actual":null,"estimate":"4.85"},"report":{"date":"2027-01-27","timing":"pm"}},
		{"eps":{"actual":"4.89","estimate":"4.72"},"report":{"date":"2026-10-28","timing":"pm"}}]}}`)
	got, err := parseEarnings(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Date != "2026-10-28" || !got[0].HasActual || got[1].HasActual || !got[1].HasEst {
		t.Fatalf("earnings = %+v", got)
	}
}
