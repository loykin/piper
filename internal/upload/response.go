package upload

import "time"

// The uploads' HTTP response bodies, built only by their constructors;
// handlers never serialize Upload itself.

// Response is the API shape of an upload.
type Response struct {
	ProjectID string    `json:"project_id"`
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	FileCount int       `json:"file_count"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// NewResponse builds the API shape of u.
func NewResponse(u *Upload) Response {
	return Response(*u)
}

// NewResponses builds the API shape of each upload; never nil.
func NewResponses(uploads []*Upload) []Response {
	out := make([]Response, 0, len(uploads))
	for _, u := range uploads {
		out = append(out, NewResponse(u))
	}
	return out
}

// File is one file of an upload: its path inside the upload folder.
type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// DetailResponse is an upload plus its file list.
type DetailResponse struct {
	Response
	Files []File `json:"files"`
}

// NewDetailResponse builds the API shape of u with its files.
func NewDetailResponse(u *Upload, files []File) DetailResponse {
	return DetailResponse{Response: NewResponse(u), Files: files}
}
