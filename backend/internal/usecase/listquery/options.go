package listquery

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"server_nesting_optimizer/pkg/apperror"
)

// Options narrows an already owner-scoped collection.
type Options struct {
	Search string
	ID     int64
	Sort   string
}

func Parse(search, sort string) (Options, error) {
	search = strings.TrimSpace(search)
	if !utf8.ValidString(search) || strings.ContainsRune(search, 0) || utf8.RuneCountInString(search) > 200 {
		return Options{}, apperror.Validation("invalid search", apperror.NewFieldError("q", apperror.FieldCodeInvalid, "search must contain at most 200 characters"))
	}
	switch sort {
	case "", "name", "-name", "created_at", "-created_at":
	default:
		return Options{}, apperror.Validation("invalid order", apperror.NewFieldError("sort", apperror.FieldCodeInvalid, "unsupported ordering"))
	}
	var id int64
	if value, err := strconv.ParseInt(strings.TrimPrefix(search, "#"), 10, 64); err == nil && value > 0 {
		id = value
	}
	return Options{Search: search, Sort: sort, ID: id}, nil
}
