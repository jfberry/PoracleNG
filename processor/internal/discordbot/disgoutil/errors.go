package disgoutil

import (
	"errors"

	"github.com/disgoorg/disgo/rest"
)

// RESTErrorCode returns the Discord JSON error code carried by err (searching
// wrapped errors), or 0 when err is not a Discord API error.
func RESTErrorCode(err error) int {
	var re *rest.Error
	if errors.As(err, &re) && re != nil {
		return int(re.Code)
	}
	return 0
}
