package publish

import (
	"errors"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// alreadyGone reports Telegram saying the message is not there any more.
func alreadyGone(err error) bool {
	var api *tg.APIError
	return errors.As(err, &api) && api.Code == 400 && strings.Contains(api.Description, "message to delete not found")
}
