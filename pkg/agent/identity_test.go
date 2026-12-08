package agent

import "testing"

func TestFullName(t *testing.T) {
	tests := []struct{ raw, want string }{
		// prefix#firstname#middlename#lastname
		{"นาย#สมชาย##ใจดี", "นายสมชาย ใจดี"},
		{"นาย#สมชาย#จันทร์#ใจดี", "นายสมชาย จันทร์ ใจดี"},
		{"#สมชาย##ใจดี", "สมชาย ใจดี"},
		// the name has more parts than the card has fields, the parts after the last name are dropped
		{"นายสมชาย#สมชาย#ใจดี#สุขสันต์#เกิดใหม่", "นายสมชายสมชาย ใจดี สุขสันต์"},
		// the name is not complete, NewNameFromRaw of go-thai-smartcard can not be used
		{"นายสมชาย#สมชาย ใจดี", "นายสมชาย สมชาย ใจดี"},
		{"สมชาย", "สมชาย"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := fullName(tt.raw); got != tt.want {
			t.Errorf("fullName(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}
