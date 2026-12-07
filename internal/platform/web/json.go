package web

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
)

func ReadJSON[T any](c *gin.Context) (*T, bool) {
	media, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if media != "application/json" {
		Fail(c, http.StatusUnsupportedMediaType, "unsupported_media_type", "Send an application/json request body.")
		return nil, false
	}
	var input *T
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&input)
	if err == nil && input != nil {
		err = decoder.Decode(new(json.RawMessage))
		if errors.Is(err, io.EOF) {
			return input, true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		Fail(c, http.StatusRequestEntityTooLarge, "body_too_large", "The request body is too large.")
	} else {
		Fail(c, http.StatusBadRequest, "invalid_json", "Send a single JSON object with supported fields.")
	}
	return nil, false
}
