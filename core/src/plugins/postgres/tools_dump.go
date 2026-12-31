/*
 * Copyright 2026 Clidey, Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
)

const (
	maxProgramOutput   = 256 << 10
	maxRestoreWarnings = 50
)

// clientProgram is how pg_dump and pg_restore reach a database: through a
// private socket of this process, so that TLS, certificates, and the way out
// are the same as for every other connection.
type clientProgram struct {
	path     string
	conninfo string
	env      []string
	relay    *relay
}

func conninfoValue(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value) + "'"
}

func (p *PostgresPlugin) clientProgram(ctx context.Context, config *engine.PluginConfig, name string) (*clientProgram, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, dbtools.ErrProgramMissing
	}
	connConfig, _, err := p.connectionConfig(config)
	if err != nil {
		return nil, err
	}
	relay, err := startRelay(ctx, &connConfig.Config)
	if err != nil {
		return nil, err
	}
	return &clientProgram{
		path: path, relay: relay,
		conninfo: "host=" + conninfoValue(relay.directory) + " port=" + relayPort + " user=" + conninfoValue(connConfig.User) + " dbname=" + conninfoValue(connConfig.Database) +
			" sslmode=disable gssencmode=disable application_name=WhoDB",
		// Nothing of the server's own environment reaches the program.
		env: []string{"PGPASSWORD=" + connConfig.Password, "PGPASSFILE=" + os.DevNull, "PGSYSCONFDIR=" + os.DevNull, "HOME=" + os.DevNull, "LC_ALL=C", "TMPDIR=" + os.TempDir()},
	}, nil
}

// tailBuffer keeps the end of what a program prints.
type tailBuffer struct{ data []byte }

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if extra := len(b.data) - maxProgramOutput; extra > 0 {
		b.data = append([]byte(nil), b.data[extra:]...)
	}
	return len(p), nil
}

func (c *clientProgram) command(ctx context.Context, args ...string) (*exec.Cmd, *tailBuffer) {
	command := exec.CommandContext(ctx, c.path, append([]string{"--no-password", "--dbname=" + c.conninfo}, args...)...) // #nosec G204 -- a fixed program; every argument is built here
	command.Env = c.env
	command.WaitDelay = 5 * time.Second
	output := &tailBuffer{}
	command.Stderr = output
	return command, output
}

func (c *clientProgram) failure(ctx context.Context, name string, err error, output *tailBuffer) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := c.relay.dialError(); err != nil {
		return err
	}
	text := strings.TrimSpace(string(output.data))
	if text == "" {
		return fmt.Errorf("%s: %w", name, err)
	}
	lines := strings.Split(text, "\n")
	return errors.New(strings.Join(lines[:min(len(lines), 20)], "\n"))
}

// Dump writes a backup of the current database to w.
func (p *PostgresPlugin) Dump(ctx context.Context, config *engine.PluginConfig, options dbtools.DumpOptions, w io.Writer) error {
	program, err := p.clientProgram(ctx, config, "pg_dump")
	if err != nil {
		return err
	}
	defer program.relay.close()
	args := []string{"--format=custom"}
	if options.Plain {
		args = []string{"--format=plain", "--compress=gzip"}
	}
	if options.SchemaOnly {
		args = append(args, "--schema-only")
	}
	command, output := program.command(ctx, args...)
	command.Stdout = w
	if err := command.Run(); err != nil {
		return program.failure(ctx, "pg_dump", err, output)
	}
	return nil
}

var restoreErrorLine = regexp.MustCompile(`(?m)^pg_restore: (?:error: )?(?:could not execute query: )?(.+)$`)

// Restore loads a dump into the current database. Replacing is all or nothing;
// filling a new database continues past errors and returns them.
func (p *PostgresPlugin) Restore(ctx context.Context, config *engine.PluginConfig, options dbtools.RestoreOptions, r io.Reader) ([]string, error) {
	program, err := p.clientProgram(ctx, config, "pg_restore")
	if err != nil {
		return nil, err
	}
	defer program.relay.close()
	args := []string{"--format=custom"}
	if !options.KeepOwners {
		args = append(args, "--no-owner", "--no-privileges")
	}
	if options.Replace {
		args = append(args, "--clean", "--if-exists", "--single-transaction", "--exit-on-error")
	}
	command, output := program.command(ctx, args...)
	command.Stdin = r
	err = command.Run()
	if err == nil {
		return nil, nil
	}
	if !bytes.Contains(output.data, []byte("errors ignored on restore")) || ctx.Err() != nil {
		return nil, program.failure(ctx, "pg_restore", err, output)
	}
	warnings := []string{}
	for _, match := range restoreErrorLine.FindAllSubmatch(output.data, -1) {
		line := string(match[1])
		if strings.HasPrefix(line, "warning:") || strings.HasPrefix(line, "from TOC entry") || strings.HasPrefix(line, "while ") || strings.HasPrefix(line, "in ") {
			continue
		}
		if len(warnings) == maxRestoreWarnings {
			warnings = append(warnings, "…")
			break
		}
		warnings = append(warnings, strings.TrimPrefix(line, "ERROR:  "))
	}
	return warnings, nil
}
