package server

import (
	"net/http"
	"strconv"
)

// previousRequested reports whether a log stream should show the output from
// before the container last stopped. /features advertises the option.
func previousRequested(r *http.Request) bool {
	previous, _ := strconv.ParseBool(r.URL.Query().Get("previous"))
	return previous
}
