package models

import "testing"

func TestCanTransition(t *testing.T) {
	cases := []struct {
		from, to string
		ok       bool
	}{
		{StatusOpen, StatusInProgress, true},
		{StatusOpen, StatusOpen, true},
		{StatusInProgress, StatusResolved, true},
		{StatusWaitingCustomer, StatusClosed, true},
		{StatusResolved, StatusOpen, true},
		{StatusResolved, StatusInProgress, false},
		{StatusResolved, StatusWaitingCustomer, false},
		{StatusClosed, StatusOpen, false},
		{StatusClosed, StatusClosed, false},
	}
	for _, c := range cases {
		if got := CanTransition(c.from, c.to); got != c.ok {
			t.Errorf("CanTransition(%s, %s) = %v, want %v", c.from, c.to, got, c.ok)
		}
	}
}

func TestStatusAfterMessage(t *testing.T) {
	cases := []struct {
		cur             string
		staff, internal bool
		want            string
		wantErr         bool
	}{
		{StatusOpen, false, false, StatusOpen, false},
		{StatusInProgress, false, false, StatusInProgress, false},
		{StatusWaitingCustomer, false, false, StatusOpen, false},
		{StatusResolved, false, false, StatusOpen, false},
		{StatusOpen, true, false, StatusWaitingCustomer, false},
		{StatusResolved, true, false, StatusWaitingCustomer, false},
		{StatusInProgress, true, true, StatusInProgress, false},
		{StatusClosed, false, false, "", true},
		{StatusClosed, true, true, "", true},
	}
	for _, c := range cases {
		got, err := StatusAfterMessage(c.cur, c.staff, c.internal)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("StatusAfterMessage(%s, staff=%v, internal=%v) = %q, %v", c.cur, c.staff, c.internal, got, err)
		}
	}
}

func TestEnums(t *testing.T) {
	if !ValidStatus("open") || ValidStatus("pending") {
		t.Error("status")
	}
	if !ValidPriority("urgent") || ValidPriority("critical") {
		t.Error("priority")
	}
	if !ValidCategory("billing") || ValidCategory("sales") {
		t.Error("category")
	}
	if !(User{Role: RoleAdmin}).IsStaff() || (User{Role: RoleCustomer}).IsStaff() {
		t.Error("IsStaff")
	}
}
