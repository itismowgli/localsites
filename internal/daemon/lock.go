package daemon

import (
	"errors"
	"os"
	"path/filepath"
)

// lockData makes sure only one service uses a data folder. The socket check in api.Listen isn't
// enough: if the socket file is deleted under a running service, a second one would start on the
// same databases. The returned file must stay open for as long as the service runs.
func lockData(data string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(data, "service.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := tryLock(f); err != nil {
		f.Close()
		return nil, errors.New("LocalSites is already running (another service holds " + f.Name() + ")")
	}
	return f, nil
}
