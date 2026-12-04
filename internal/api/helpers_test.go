package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestParseFeverIDs(t *testing.T) {
	var fifty, sixty []string
	var want50 []int64
	for i := 1; i <= 60; i++ {
		s := strconv.Itoa(i)
		sixty = append(sixty, s)
		if i <= 50 {
			fifty = append(fifty, s)
			want50 = append(want50, int64(i))
		}
	}
	for _, tc := range []struct {
		name string
		in   string
		want []int64
	}{
		{"empty", "", []int64{}},
		{"simple", "1,2,3", []int64{1, 2, 3}},
		{"spaces and blanks", " 4 , ,5,, 6 ", []int64{4, 5, 6}},
		{"non-numeric dropped", "7,abc,8,-9,1.5", []int64{7, 8, -9}},
		{"exactly 50", strings.Join(fifty, ","), want50},
		{"capped at 50", strings.Join(sixty, ","), want50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseFeverIDs(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parseFeverIDs(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestBoolInt(t *testing.T) {
	if boolInt(true) != 1 || boolInt(false) != 0 {
		t.Errorf("boolInt(true,false) = %d,%d, want 1,0", boolInt(true), boolInt(false))
	}
}

// internalError must never echo the underlying error text to the client.
func TestInternalError_GenericBody(t *testing.T) {
	rec := httptest.NewRecorder()
	internalError(rec, "op", errors.New("UNIQUE constraint failed: users.secret_column /var/lib/ember.db"))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"internal"`) {
		t.Errorf("body = %s, want internal error code", body)
	}
	for _, leak := range []string{"UNIQUE", "secret_column", "/var/lib"} {
		if strings.Contains(body, leak) {
			t.Errorf("body leaks %q: %s", leak, body)
		}
	}
}
