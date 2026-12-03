package framework

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Rules maps struct field names to comma-separated validation rules:
//
//	validate.Rules{"Email": "required,email", "Name": "required,min=2,max=64"}
//
// Supported rules: required, email, min=N, max=N (string length or numeric
// value), len=N, oneof=a|b|c.
type Rules map[string]string

// FieldError describes one failed validation rule.
type FieldError struct {
	Field  string `json:"field"`
	Rule   string `json:"rule"`
	Detail string `json:"detail"`
}

func (e FieldError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Detail)
}

// ValidationError aggregates all failed rules of a validation run.
type ValidationError struct {
	Errors []FieldError `json:"errors"`
}

func (e *ValidationError) Error() string {
	parts := make([]string, len(e.Errors))
	for i, fieldErr := range e.Errors {
		parts[i] = fieldErr.Error()
	}
	return strings.Join(parts, "; ")
}

// Has reports whether validation failed for the given field.
func (e *ValidationError) Has(field string) bool {
	for _, fieldErr := range e.Errors {
		if fieldErr.Field == field {
			return true
		}
	}
	return false
}

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// Validate checks a struct value against Rules and returns nil or a
// *ValidationError listing every failed rule.
func Validate(value any, rules Rules) error {
	v := reflect.Indirect(reflect.ValueOf(value))
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return fmt.Errorf("validate: expected a struct, got %T", value)
	}

	var failures []FieldError
	fields := make([]string, 0, len(rules))
	for field := range rules {
		fields = append(fields, field)
	}
	sort.Strings(fields)

	for _, fieldName := range fields {
		field := v.FieldByName(fieldName)
		if !field.IsValid() {
			failures = append(failures, FieldError{Field: fieldName, Rule: "", Detail: "unknown field"})
			continue
		}
		for _, rule := range strings.Split(rules[fieldName], ",") {
			rule = strings.TrimSpace(rule)
			if rule == "" {
				continue
			}
			if failure, ok := applyRule(fieldName, field, rule); !ok {
				failures = append(failures, failure)
			}
		}
	}

	if len(failures) > 0 {
		return &ValidationError{Errors: failures}
	}
	return nil
}

// Validate checks a struct against Rules; shorthand for framework.Validate.
func (c *Context) Validate(value any, rules Rules) error {
	return Validate(value, rules)
}

func applyRule(name string, field reflect.Value, rule string) (FieldError, bool) {
	switch {
	case rule == "required":
		if field.IsZero() {
			return FieldError{Field: name, Rule: "required", Detail: "is required"}, false
		}
	case rule == "email":
		if !emailPattern.MatchString(fmt.Sprint(valueInterface(field))) {
			return FieldError{Field: name, Rule: "email", Detail: "must be a valid email"}, false
		}
	case strings.HasPrefix(rule, "min="), strings.HasPrefix(rule, "max="), strings.HasPrefix(rule, "len="):
		return applySizeRule(name, field, rule)
	case strings.HasPrefix(rule, "oneof="):
		options := strings.Split(strings.TrimPrefix(rule, "oneof="), "|")
		actual := fmt.Sprint(valueInterface(field))
		for _, option := range options {
			if actual == option {
				return FieldError{}, true
			}
		}
		return FieldError{Field: name, Rule: rule, Detail: "must be one of: " + strings.Join(options, ", ")}, false
	default:
		return FieldError{Field: name, Rule: rule, Detail: "unknown rule"}, false
	}
	return FieldError{}, true
}

func applySizeRule(name string, field reflect.Value, rule string) (FieldError, bool) {
	op, arg, _ := strings.Cut(rule, "=")
	limit, err := strconv.ParseFloat(arg, 64)
	if err != nil {
		return FieldError{Field: name, Rule: rule, Detail: "invalid rule argument"}, false
	}

	var actual float64
	switch kind := reflect.Indirect(field).Kind(); kind {
	case reflect.String:
		actual = float64(len([]rune(field.String())))
	case reflect.Slice, reflect.Array, reflect.Map:
		actual = float64(field.Len())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		actual = float64(field.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		actual = float64(field.Uint())
	case reflect.Float32, reflect.Float64:
		actual = field.Float()
	default:
		return FieldError{Field: name, Rule: rule, Detail: "not applicable to this field type"}, false
	}

	fail := func(detail string) (FieldError, bool) {
		return FieldError{Field: name, Rule: rule, Detail: detail}, false
	}
	switch op {
	case "min":
		if actual < limit {
			return fail(fmt.Sprintf("must be at least %v", arg))
		}
	case "max":
		if actual > limit {
			return fail(fmt.Sprintf("must be at most %v", arg))
		}
	case "len":
		if actual != limit {
			return fail(fmt.Sprintf("must be exactly %v", arg))
		}
	}
	return FieldError{}, true
}

func valueInterface(field reflect.Value) any {
	if field.CanInterface() {
		return field.Interface()
	}
	return nil
}
