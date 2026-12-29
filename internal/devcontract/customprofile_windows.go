package devcontract

func publishCustomProfileJSON(source, destination string) error {
	// The temporary file is already synchronized.
	return ReplaceFileWriteThrough(source, destination)
}
