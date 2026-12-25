package rt

import (
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unicode/utf8"
)

// Natives of Std.File (std/Std/File.kelp). Each gives a status and a message,
// since a native cannot make a FileError.

const (
	fileDone = iota
	fileNotFound
	fileDenied
	fileNotText
	fileFailed
)

type fileStatus = struct {
	F0 int64
	F1 string
}

// statusOf sorts an error of Go's into the cases of FileError. The message is
// the system's own, without the operation and the path that Go puts before it.
func statusOf(err error) fileStatus {
	switch {
	case err == nil:
		return fileStatus{fileDone, ""}
	case errors.Is(err, fs.ErrNotExist):
		return fileStatus{fileNotFound, ""}
	case errors.Is(err, fs.ErrPermission):
		return fileStatus{fileDenied, ""}
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return fileStatus{fileFailed, kelpText(err.Error())}
}

func N_Std_File__read(path string) fileStatus {
	data, err := os.ReadFile(path)
	switch {
	case err != nil:
		return statusOf(err)
	case !utf8.Valid(data):
		return fileStatus{fileNotText, ""}
	}
	return fileStatus{fileDone, string(data)}
}

func N_Std_File__readBytes(path string) struct {
	F0 int64
	F1 string
	F2 []uint8
} {
	data, err := os.ReadFile(path)
	s := statusOf(err)
	return struct {
		F0 int64
		F1 string
		F2 []uint8
	}{s.F0, s.F1, data}
}

func N_Std_File__readPart(path string, start, length int64) struct {
	F0 int64
	F1 string
	F2 []uint8
} {
	var part []byte
	file, err := os.Open(path)
	if err == nil {
		// Only as much as is there is taken from memory, whatever length was asked for.
		part, err = io.ReadAll(io.NewSectionReader(file, start, length))
		file.Close()
	}
	s := statusOf(err)
	return struct {
		F0 int64
		F1 string
		F2 []uint8
	}{s.F0, s.F1, part}
}

func N_Std_File__writeBytes(path string, data []uint8) fileStatus {
	return statusOf(os.WriteFile(path, data, 0o666))
}

func N_Std_File__write(path, text string) fileStatus {
	return statusOf(os.WriteFile(path, []byte(text), 0o666))
}

func N_Std_File__replace(path, text string) fileStatus {
	return statusOf(replaceFile(path, []byte(text), false))
}

func N_Std_File__writePrivate(path string, data []uint8) fileStatus {
	return statusOf(replaceFile(path, data, true))
}

// replaceFile writes the data beside the file and renames it into its place. A
// private file is only its owner's from the moment it is made; another keeps
// the permissions of the one it replaces. The data reaches the disk before the rename, so that a crash leaves the old
// content or the new one.
func replaceFile(path string, data []byte, private bool) (err error) {
	path = linked(path)
	old, err := os.Stat(path)
	// 0o666 less the umask, as for any new file.
	create, mode, set := fs.FileMode(0o666), fs.FileMode(0), err == nil
	switch {
	case private:
		create, mode, set = 0o600, 0o600, true
	case set:
		mode = old.Mode().Perm()
	}
	var f *os.File
	for {
		name := path + "." + strconv.FormatUint(rand.Uint64(), 36) + ".new"
		f, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, create)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if set {
		if err = f.Chmod(mode); err != nil {
			return err
		}
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// linked is where a path leads, also when nothing is there yet.
func linked(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	for range 40 { // as many as the system follows
		target, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Dir(path) + "/" + target
		}
		path = target
	}
	return path
}

func N_Std_File__append(path, text string) fileStatus {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return statusOf(err)
	}
	_, err = f.WriteString(text)
	return statusOf(errors.Join(err, f.Close()))
}

func N_Std_File__appendPrivate(path string, data []uint8) fileStatus {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return statusOf(err)
	}
	// It may have been there, open to others.
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(data)
	}
	return statusOf(errors.Join(err, f.Close()))
}

// N_Std_File__list gives the names in os.ReadDir's order, that of their bytes,
// which for UTF-8 is that of Kelp's strings.
func N_Std_File__list(path string) struct {
	F0 int64
	F1 string
	F2 []string
} {
	entries, err := os.ReadDir(path)
	s := statusOf(err)
	names := []string{}
	if err == nil {
		for _, e := range entries {
			names = append(names, kelpText(e.Name()))
		}
	}
	return struct {
		F0 int64
		F1 string
		F2 []string
	}{s.F0, s.F1, names}
}

type fileInfo = struct {
	F0 int64
	F1 string
	F2 bool
	F3 struct {
		F0 bool
		F1 int64
	}
	F4 struct {
		F0 int64
		F1 string
	}
}

// N_Std_File__info finds nothing, without failing, also where a part of the
// path before the last is a file.
func N_Std_File__info(path string) fileInfo {
	var r fileInfo
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
	case err != nil:
		s := statusOf(err)
		r.F0, r.F1 = s.F0, s.F1
	default:
		r.F2 = true
		r.F3.F0, r.F3.F1 = info.IsDir(), info.Size()
		t := info.ModTime()
		r.F4.F0, r.F4.F1 = t.Unix(), t.UTC().Format(time.RFC3339Nano)
	}
	return r
}

func N_Std_File__resolved(path string) struct {
	F0 int64
	F1 string
	F2 string
} {
	found, err := filepath.EvalSymlinks(path)
	if err == nil {
		found, err = filepath.Abs(found)
	}
	s := statusOf(err)
	if errors.Is(err, syscall.ENOTDIR) {
		s = fileStatus{fileNotFound, ""}
	}
	return struct {
		F0 int64
		F1 string
		F2 string
	}{s.F0, s.F1, kelpText(found)}
}

func N_Std_File__createFolder(path string) fileStatus { return statusOf(os.MkdirAll(path, 0o777)) }

// N_Std_File__createPrivateFolder makes every folder that is missing private,
// and the last one also when it was there.
func N_Std_File__createPrivateFolder(path string) fileStatus {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return statusOf(err)
	}
	info, err := os.Stat(path)
	if err == nil && info.Mode().Perm() != 0o700 {
		err = os.Chmod(path, 0o700)
	}
	return statusOf(err)
}

func N_Std_File__remove(path string) fileStatus { return statusOf(os.Remove(path)) }

func N_Std_File__makeTemporary() struct {
	F0 int64
	F1 string
	F2 string
} {
	folder, err := os.MkdirTemp("", "kelp-")
	s := statusOf(err)
	if err != nil {
		folder = os.TempDir() // what the error is about
	}
	return struct {
		F0 int64
		F1 string
		F2 string
	}{s.F0, s.F1, folder}
}

// N_Std_File__removeAll removes a folder and what is in it. A folder in it that
// the action made read-only is made writable first.
func N_Std_File__removeAll(path string) fileStatus {
	err := os.RemoveAll(path)
	if err != nil {
		filepath.WalkDir(path, func(p string, d fs.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				os.Chmod(p, 0o700) // best effort: RemoveAll reports what is left
			}
			return nil
		})
		err = os.RemoveAll(path)
	}
	return statusOf(err)
}
