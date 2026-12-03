// Package validate is a thin facade over the ORDIN validation core so
// handlers can import a dedicated package:
//
//	user, err := ordin.Bind[User](c)
//	if err := c.Validate(user, validate.Rules{
//	    "Email": "required,email",
//	    "Name":  "required,min=2,max=64",
//	}); err != nil {
//	    return c.BadRequest(err)
//	}
package validate

import "github.com/savuerka/ordin/framework"

// Rules maps struct field names to comma-separated validation rules.
type Rules = framework.Rules

// Error describes one failed rule.
type Error = framework.FieldError

// ValidationError aggregates all failed rules.
type ValidationError = framework.ValidationError

// Struct checks a struct value against rules.
func Struct(value any, rules Rules) error {
	return framework.Validate(value, rules)
}
