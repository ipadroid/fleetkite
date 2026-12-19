package executor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func streamDirectory(ctx context.Context, conn plugin.ServerConnection, store *PrivilegedFileStore, entries []directoryTransferEntry, limit int64) (plugin.WriteOutcome, error) {
	if err := ctx.Err(); err != nil {
		return plugin.WriteOutcome{}, err
	}
	privileged := store != nil
	command := "/bin/bash -c " + util.ShellEscape(directoryStreamHelper) + " fleetkite " +
		util.ShellEscape(privilegedFileHelper) + " " + strconv.FormatInt(limit, 10)
	session, err := conn.NewSession()
	if err != nil {
		return plugin.WriteOutcome{}, err
	}
	defer session.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	var input io.Reader = reader
	if privileged {
		command = store.command(command)
		if store.password != "" {
			command = store.sudoWithPassword(command)
			input = io.MultiReader(strings.NewReader(store.password+"\n"), input)
		}
	}
	written := make(chan error, 1)
	go func() {
		err := writeDirectoryArchive(ctx, writer, entries, privileged)
		writer.CloseWithError(err)
		written <- err
	}()
	session.Stdin = input
	stdout := fileSessionOutput{limit: 1024}
	stderr := fileSessionOutput{limit: 16 << 10}
	session.Stdout = &stdout
	session.Stderr = &stderr
	runErr := session.Run(command)
	reader.Close()
	archiveErr := <-written
	if runErr != nil {
		if ctx.Err() != nil {
			return plugin.WriteOutcome{Unconfirmed: true}, ctx.Err()
		}
		return plugin.WriteOutcome{Unconfirmed: true}, fmt.Errorf("remote file %s: %w (%s)", "recursive upload", runErr, strings.TrimSpace(stderr.data.String()))
	}
	if stdout.truncated {
		return plugin.WriteOutcome{Unconfirmed: true}, fmt.Errorf("remote file %s exceeded its output limit", "recursive upload")
	}
	if archiveErr != nil {
		return plugin.WriteOutcome{Unconfirmed: true}, archiveErr
	}
	return plugin.WriteOutcome{Applied: true}, nil
}

func writeDirectoryArchive(ctx context.Context, output io.Writer, entries []directoryTransferEntry, privileged bool) error {
	compressed, err := gzip.NewWriterLevel(output, gzip.BestSpeed)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(compressed)
	write := func(name string, data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := archive.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err := archive.Write(data)
		return err
	}
	var manifest bytes.Buffer
	for i, entry := range entries {
		if !entry.changed {
			continue
		}
		name := strconv.Itoa(i)
		operation, expected, mode := "stream", "", fmt.Sprintf("%04o", entry.mode)
		if privileged {
			operation, expected, mode = "write", entry.prior.Identity, ""
		}
		if entry.dir {
			operation, expected, name = "mkdir-stream", "directory", ""
			if privileged {
				operation = "manage"
			}
		} else if err := write(name, entry.data); err != nil {
			return err
		}
		fmt.Fprintf(&manifest, "%s\x00%s\x00%s\x00%s\x00%s\x00", operation, entry.remote, expected, mode, name)
	}
	if err := write("manifest", manifest.Bytes()); err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return compressed.Close()
}

const directoryStreamHelper = `
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C
umask 077
helper=$1 limit=$2
stage=$(mktemp -d /tmp/.fleetkite-directory.XXXXXXXX)
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 1' HUP INT TERM
# The controller creates the archive, with only numeric file names and manifest.
# Finish unpacking before touching any destination entry.
gzip -dc | tar -xf - -C "$stage" --ignore-zeros --no-same-owner --no-same-permissions
exec 8<"$stage/manifest"
while IFS= read -r -d '' op <&8; do
    IFS= read -r -d '' dest <&8
    IFS= read -r -d '' expected <&8
    IFS= read -r -d '' mode <&8
    IFS= read -r -d '' member <&8
    if [[ -z $member ]]; then
        /bin/bash -c "$helper" fleetkite "$op" "$dest" "$expected" '' '' '' "$limit" '' </dev/null >/dev/null
    else
        /bin/bash -c "$helper" fleetkite "$op" "$dest" "$expected" "$mode" '' '' "$limit" '' <"$stage/$member"
    fi
done
`
