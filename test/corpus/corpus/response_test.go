package corpus

import (
	"reflect"
	"testing"
)

func TestParseResponseOK(t *testing.T) {
	out := []byte(`{"v":1,"status":"ok","url":"https://x.test/","outline":[{"role":"searchbox","name":"Search"},{"role":"heading","name":"Hi","level":1}],"tokens":120,"unnamed":4,"truncated":true,"page":2,"pages":5,"next_page":3}`)
	p, f := ParseResponse(out, 850)
	if f != nil {
		t.Fatalf("unexpected failure %+v", f)
	}
	want := Page{
		Index: 2, Pages: 5, Tokens: 120, Unnamed: 4, LatencyMS: 850,
		Entries: []Entry{{"searchbox", "Search"}, {"heading", "Hi"}},
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("got %+v want %+v", p, want)
	}
}

func TestParseResponseSinglePage(t *testing.T) {
	p, f := ParseResponse([]byte(`{"v":1,"status":"ok","outline":[],"tokens":3}`), 10)
	if f != nil || p.Pages != 0 || p.Index != 0 || p.Tokens != 3 || len(p.Entries) != 0 {
		t.Fatalf("%+v %+v", p, f)
	}
}

func TestParseResponseFailure(t *testing.T) {
	_, f := ParseResponse([]byte(`{"v":1,"status":"failed","reason":"timeout","message":"page did not load within 30s"}`), 30000)
	if f == nil || f.Reason != "timeout" || f.Message != "page did not load within 30s" {
		t.Fatalf("%+v", f)
	}
}

func TestParseResponseGarbage(t *testing.T) {
	for name, in := range map[string]string{"empty": "", "not json": "panic: boom", "no status": `{"v":1}`} {
		_, f := ParseResponse([]byte(in), 1)
		if f == nil || f.Reason != "bad_output" {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func TestParseResponseStatusWithoutReason(t *testing.T) {
	_, f := ParseResponse([]byte(`{"v":1,"status":"daemon_error"}`), 1)
	if f == nil || f.Reason != "daemon_error" {
		t.Fatalf("a non-ok status without a reason must fall back to the status: %+v", f)
	}
}
