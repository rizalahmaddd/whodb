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
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	relayPort       = "5432"
	maxRelayMessage = 1 << 10

	authenticationSASL = 10
)

var (
	sslRequest = []byte{0, 0, 0, 8, 4, 210, 22, 47}

	// pg_restore 17 and later sends this to every server, and those before 17
	// reject it. The replacement has the same length and is set to 0 anyway.
	transactionTimeout = []byte("SET transaction_timeout = 0;")
	statementTimeout   = []byte("SET statement_timeout   = 0;")
)

// relay forwards the connections of a client program from a socket only this
// user can open.
type relay struct {
	directory string
	listener  net.Listener
	config    *pgconn.Config
	cancel    context.CancelFunc
	running   sync.WaitGroup

	mu     sync.Mutex
	failed error
}

func startRelay(ctx context.Context, config *pgconn.Config) (*relay, error) {
	directory, err := os.MkdirTemp("", "whodb-") // created with mode 0700
	if err != nil {
		return nil, err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", filepath.Join(directory, ".s.PGSQL."+relayPort))
	if err != nil {
		_ = os.RemoveAll(directory)
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &relay{directory: directory, listener: listener, config: config, cancel: cancel}
	r.running.Go(func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			r.running.Go(func() { r.serve(ctx, client) })
		}
	})
	return r, nil
}

func (r *relay) close() {
	r.cancel()
	_ = r.listener.Close()
	r.running.Wait()
	_ = os.RemoveAll(r.directory)
}

// dialError returns why the database could not be reached, if that happened.
func (r *relay) dialError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failed
}

func (r *relay) dial(ctx context.Context) (net.Conn, error) {
	if r.config.ConnectTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.config.ConnectTimeout)
		defer cancel()
	}
	addresses := []string{r.config.Host}
	network, _ := pgconn.NetworkAddress(r.config.Host, r.config.Port)
	if network != "unix" && r.config.LookupFunc != nil {
		found, err := r.config.LookupFunc(ctx, r.config.Host)
		if err != nil {
			return nil, err
		}
		addresses = found
	}
	var failures error
	for _, address := range addresses {
		network, target := pgconn.NetworkAddress(address, r.config.Port)
		conn, err := r.config.DialFunc(ctx, network, target)
		if err == nil && r.config.TLSConfig != nil {
			conn, err = startTLS(ctx, conn, r.config.TLSConfig)
		}
		if err == nil {
			return conn, nil
		}
		failures = errors.Join(failures, err)
	}
	return nil, failures
}

func startTLS(ctx context.Context, conn net.Conn, config *tls.Config) (net.Conn, error) {
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	answer := make([]byte, 1)
	_, err := conn.Write(sslRequest)
	if err == nil {
		_, err = io.ReadFull(conn, answer)
	}
	if err == nil && answer[0] != 'S' {
		err = errors.New("the server refused a TLS connection")
	}
	secured := tls.Client(conn, config)
	if err == nil {
		err = secured.HandshakeContext(ctx)
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return secured, nil
}

func (r *relay) serve(ctx context.Context, client net.Conn) {
	server, err := r.dial(ctx)
	if err != nil {
		r.mu.Lock()
		r.failed = err
		r.mu.Unlock()
		_ = client.Close()
		return
	}
	stop := context.AfterFunc(ctx, func() {
		_ = client.Close()
		_ = server.Close()
	})
	defer stop()
	var answers sync.WaitGroup
	answers.Go(func() {
		_ = forwardAnswers(client, server)
		_ = client.Close()
	})
	_ = forwardRequests(server, client)
	_ = server.Close()
	answers.Wait()
}

// forwardAnswers copies the messages of the server. Over TLS it also offers to
// sign in bound to the TLS channel, which a client on a plain socket refuses.
func forwardAnswers(client io.Writer, server io.Reader) error {
	header := make([]byte, 5)
	if _, err := io.ReadFull(server, header); err != nil {
		return err
	}
	length := binary.BigEndian.Uint32(header[1:])
	if header[0] == 'R' && length > 8 && length <= maxRelayMessage {
		offer := make([]byte, length-4)
		if _, err := io.ReadFull(server, offer); err != nil {
			return err
		}
		if binary.BigEndian.Uint32(offer) == authenticationSASL {
			offer = bytes.Replace(offer, []byte("SCRAM-SHA-256-PLUS\x00"), nil, 1)
			binary.BigEndian.PutUint32(header[1:], uint32(len(offer)+4)) //nolint:gosec // bounded: maxRelayMessage
		}
		header = slices.Concat(header, offer)
	}
	if _, err := client.Write(header); err != nil {
		return err
	}
	_, err := io.Copy(client, server)
	return err
}

// forwardRequests copies the messages of the client. The first one has no type
// byte; the length that follows counts itself.
func forwardRequests(server io.Writer, client io.Reader) error {
	header := make([]byte, 5)
	for start := 1; ; start = 0 {
		if _, err := io.ReadFull(client, header[start:]); err != nil {
			return err
		}
		length := int64(binary.BigEndian.Uint32(header[1:])) - 4
		if length < 0 {
			return errors.New("malformed message")
		}
		if _, err := server.Write(header[start:]); err != nil {
			return err
		}
		if start == 0 && header[0] == 'Q' && length <= maxRelayMessage {
			query := make([]byte, length)
			if _, err := io.ReadFull(client, query); err != nil {
				return err
			}
			if bytes.HasPrefix(bytes.TrimSpace(query), transactionTimeout) {
				query = bytes.Replace(query, transactionTimeout, statementTimeout, 1)
			}
			if _, err := server.Write(query); err != nil {
				return err
			}
			continue
		}
		if _, err := io.CopyN(server, client, length); err != nil {
			return err
		}
	}
}
