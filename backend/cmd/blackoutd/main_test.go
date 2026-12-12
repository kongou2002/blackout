package main

import "testing"

func TestRedactor(t *testing.T) {
	r := redactor("https://rpc.example.com/v2/abcdef0123?api-key=s3cr3t", "CG-0123456789abcdef")
	got := r(`Post "https://rpc.example.com/v2/abcdef0123?api-key=s3cr3t": dial tcp; key CG-0123456789abcdef; also api-key=s3cr3t`)
	for _, secret := range []string{"abcdef0123", "s3cr3t", "CG-0123456789abcdef"} {
		if contains(got, secret) {
			t.Fatalf("%q leaks %q", got, secret)
		}
	}
	if r("plain") != "plain" || redactor("", "")("x") != "x" {
		t.Fatal("redactor changed text without secrets")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
