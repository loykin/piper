package httpx

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/loykin/piper/internal/listing"
)

// ListQuery reads the query every list endpoint takes: limit, offset, search
// and sort. It answers 400 and false for one that is not valid. It always
// has a limit: no request reads a whole list.
func ListQuery(c *gin.Context) (listing.Query, bool) {
	q := listing.Query{Limit: listing.DefaultLimit, Search: strings.TrimSpace(c.Query("search")), Sort: c.Query("sort")}
	if raw := c.Query("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > listing.MaxLimit {
			Error(c, http.StatusBadRequest, "limit must be between 1 and "+strconv.Itoa(listing.MaxLimit))
			return q, false
		}
		q.Limit = limit
	}
	if raw := c.Query("offset"); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil || offset < 0 {
			Error(c, http.StatusBadRequest, "offset must be 0 or more")
			return q, false
		}
		q.Offset = offset
	}
	return q, true
}

// WriteList answers a page of a list as an array of its responses, with the
// number of all that match in X-Total-Count, or the error of reading it.
func WriteList[T, R any](c *gin.Context, page listing.Page[T], err error, responses func([]T) []R) {
	if err != nil {
		ListError(c, err)
		return
	}
	c.Header("X-Total-Count", strconv.Itoa(page.Total))
	c.JSON(http.StatusOK, responses(page.Items))
}

// ListError answers the error of reading a list.
func ListError(c *gin.Context, err error) {
	if errors.Is(err, listing.ErrSort) {
		Error(c, http.StatusBadRequest, err.Error())
		return
	}
	InternalError(c, err)
}
