package validation

import (
	"errors"
	"strings"

	"github.com/go-playground/validator/v10"
)

func ProductValidate(value any) []string {
	err := structValidator.Struct(value)
	if err == nil {
		return nil
	}
	var validationErrors validator.ValidationErrors
	if !errors.As(err, &validationErrors) {
		return []string{err.Error()}
	}

	messages := make([]string, 0, len(validationErrors))
	for _, fieldError := range validationErrors {
		field := fieldError.Namespace()
		if dotIndex := strings.Index(field, "."); dotIndex >= 0 {
			field = field[dotIndex+1:]
		}
		rule := fieldError.Tag()
		if fieldError.Param() != "" {
			rule += "=" + fieldError.Param()
		}
		messages = append(messages, field+": "+rule)
	}
	return messages
}
