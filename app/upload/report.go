package upload

import (
	"github.com/LEX0RE/rockpload/app/tools/usererr"
)

var (
	ErrNoStorage = usererr.New(usererr.CodeStorageNone, "No storage enabled", "No storage is enabled to receive the replays.",
		"Open Storage Settings (disk icon at the top right), add or enable a storage, then save.", nil)

	ErrNoAccount = usererr.New(usererr.CodeNoAccountLoggedIn, "No account logged in", "No account is logged in, so there is no match history to upload.",
		"Log in with Authenticate. With several accounts, check them in Account Settings (person icon at the top right).", nil)

	ErrUploadBusy = usererr.New(usererr.CodeBusy, "Upload already running", "Another upload is still running.",
		"Wait for it to finish, then try again.", nil)
)

type FailureKind uint8

const (
	FailureStorage FailureKind = iota
	FailureAccount
	FailureDownload
)

type UploadFailure struct {
	Kind  FailureKind
	Name  string // the storage or the account
	Err   error
	Count int
}

type UploadReport struct {
	Uploaded      int
	SkippedOnline []string
	Failures      []*UploadFailure

	Skipped error
}

func (r *UploadReport) add(kind FailureKind, name string, err error) {
	code := usererr.Explain(err).Code

	for _, f := range r.Failures {
		if f.Kind == kind && f.Name == name && usererr.Explain(f.Err).Code == code {
			f.Count++
			f.Err = err
			return
		}
	}

	r.Failures = append(r.Failures, &UploadFailure{Kind: kind, Name: name, Err: err, Count: 1})
}

func (r *UploadReport) Failed() int {
	count := 0
	for _, f := range r.Failures {
		count += f.Count
	}

	return count
}

func blocksStorage(err error) bool {
	switch usererr.Explain(err).Code {
	case usererr.CodeHTTPUnauthorized, usererr.CodeHTTPNotFound, usererr.CodeHTTPRateLimited, usererr.CodeHTTPServer,
		usererr.CodeStorageTokenMissing, usererr.CodeStoragePathMissing,
		usererr.CodeDiskPermission, usererr.CodeDiskFull, usererr.CodeDiskReadOnly, usererr.CodeUploadCacheNotSaved,
		usererr.CodeNetwork, usererr.CodeNetworkDNS, usererr.CodeNetworkRefused, usererr.CodeNetworkTLS, usererr.CodeNetworkTimeout:
		return true
	}

	return false
}
