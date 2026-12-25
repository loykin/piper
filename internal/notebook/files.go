package notebook

// ReadyResponse builds a FSAccessReady response from a file listing.
func ReadyResponse(files []string, truncated bool) *FSListFilesResponse {
	if files == nil {
		files = []string{}
	}
	return &FSListFilesResponse{
		Files:     files,
		State:     FSAccessReady,
		Truncated: truncated,
	}
}

// UnavailableResponse returns an unavailable response.
func UnavailableResponse(msg string) *FSListFilesResponse {
	return &FSListFilesResponse{
		Files:   []string{},
		State:   FSAccessUnavailable,
		Message: msg,
	}
}
