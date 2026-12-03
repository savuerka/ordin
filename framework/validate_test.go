package framework

import (
	"errors"
	"testing"
)

type validateUser struct {
	Email string
	Name  string
	Age   int
	Role  string
}

func TestValidateOK(t *testing.T) {
	user := validateUser{Email: "a@test.com", Name: "Alice", Age: 30, Role: "admin"}
	err := Validate(user, Rules{
		"Email": "required,email",
		"Name":  "required,min=2,max=64",
		"Age":   "min=18,max=120",
		"Role":  "oneof=user|admin",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateFailures(t *testing.T) {
	user := validateUser{Email: "not-an-email", Name: "A", Age: 12, Role: "root"}
	err := Validate(user, Rules{
		"Email": "required,email",
		"Name":  "required,min=2",
		"Age":   "min=18",
		"Role":  "oneof=user|admin",
	})
	if err == nil {
		t.Fatal("expected validation error")
	}

	var validationErr *ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("expected *ValidationError, got %T", err)
	}
	for _, field := range []string{"Email", "Name", "Age", "Role"} {
		if !validationErr.Has(field) {
			t.Errorf("expected failure for %s, got %v", field, validationErr.Errors)
		}
	}
}

func TestValidateRequired(t *testing.T) {
	err := Validate(validateUser{}, Rules{"Email": "required"})
	if err == nil || !err.(*ValidationError).Has("Email") {
		t.Fatalf("expected required failure: %v", err)
	}
}

func TestValidateUnknownField(t *testing.T) {
	err := Validate(validateUser{}, Rules{"Nope": "required"})
	if err == nil {
		t.Fatal("unknown field must fail")
	}
}

func TestValidatePointerAndRuneLength(t *testing.T) {
	user := &validateUser{Name: "日本"} // 2 runes, 6 bytes
	if err := Validate(user, Rules{"Name": "len=2"}); err != nil {
		t.Fatalf("len must count runes: %v", err)
	}
}
