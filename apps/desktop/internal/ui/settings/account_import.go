package settings

// LocalBackendState describes this computer's local backend on disk without
// creating or mutating any files.
type LocalBackendState struct {
	Initialized  bool
	DownloadsDir string
}

// AccountImportResult reports the outcome of an in-process account credential
// bundle import.
type AccountImportResult struct {
	Cancelled      bool
	Exists         bool
	AccountID      string
	AccountName    string
	Region         string
	Warnings       []string
	Err            string
	RetryOverwrite func(done func(AccountImportResult))
}
