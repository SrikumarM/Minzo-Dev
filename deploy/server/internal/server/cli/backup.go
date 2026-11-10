// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"

	"github.com/batikair/pipelines/internal/server/backup"
	"github.com/batikair/pipelines/internal/server/config"
	"github.com/batikair/pipelines/internal/server/objects"
	"github.com/batikair/pipelines/internal/server/store"
)

// backupKeygen runs agenthall-server backup keygen --out <file> (ADR 0047): the private key goes
// to a new file only its owner can read, the public key to stdout.
func backupKeygen(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "the new private key file; it must not exist")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || *out == "" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	priv, pub, err := backup.GenerateKey()
	if err == nil {
		var f *os.File
		if f, err = os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			_, err = fmt.Fprintln(f, priv)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "backup keygen: %v\n", err)
		return 1
	}
	fmt.Fprintf(stderr, "private key written to %s; keep it offline, away from the server and its backups\n", *out)
	fmt.Fprintln(stdout, pub)
	return 0
}

// restore runs agenthall-server restore (ADR 0047): it decrypts a backup from a bucket or a file
// with the private key, refuses a database with tables unless forced, restores and migrates.
func restore(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, log *slog.Logger) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("destination-url", "", "s3://bucket/key of the backup")
	file := fs.String("file", "", "a backup file, such as one of a local destination under CI_BACKUP_DIR, instead of --destination-url")
	keyFile := fs.String("key", "", "the private key file")
	endpoint := fs.String("endpoint", "", "the destination's S3 endpoint, when it overrides CI_S3_ENDPOINT")
	region := fs.String("region", "", "the destination's region, when it overrides CI_S3_REGION")
	force := fs.Bool("force", false, "restore over a database that already has tables")
	accept := fs.Bool("accept-master-key-mismatch", false, "restore a backup made under another CI_MASTER_KEY")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || *keyFile == "" || (*from == "") == (*file == "") {
		fmt.Fprint(stderr, usage)
		return 2
	}
	return exit(log, func() error {
		cfg, err := config.Load(getenv)
		if err != nil {
			return err
		}
		text, err := os.ReadFile(*keyFile)
		if err != nil {
			return err
		}
		key, err := backup.ParsePrivate(string(text))
		if err != nil {
			return err
		}
		in, err := openBackup(ctx, *from, *file, objects.S3Options{Endpoint: or(*endpoint, cfg.S3Endpoint), Region: or(*region, cfg.S3Region)})
		if err != nil {
			return err
		}
		defer in.Close()
		h, plain, err := backup.Decrypt(in, key)
		if err != nil {
			return err
		}
		if err := backup.Check(h, getenv("CI_MASTER_KEY"), *accept); errors.Is(err, backup.ErrMasterKey) {
			return fmt.Errorf("%w; add --accept-master-key-mismatch to restore anyway", err)
		} else if err != nil {
			return err
		}
		pool, err := store.Open(ctx, cfg.DatabaseURL, dbWait)
		if err != nil {
			return err
		}
		var tables int
		err = pool.QueryRow(ctx, "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&tables)
		pool.Close()
		if err != nil {
			return err
		}
		if tables > 0 && !*force {
			return fmt.Errorf("the database already has %d tables; restore replaces all of them only with --force", tables)
		}
		fmt.Fprintf(stdout, "restoring a backup of agenthall-server %s, schema %d (%s), made %s\n", h.ServerVersion, h.SchemaVersion,
			h.SchemaName, h.CreatedAt.Format("2006-01-02 15:04:05Z"))
		if err := backup.Restore(ctx, cfg.DatabaseURL, plain); err != nil {
			return err
		}
		migrated, err := backup.Migrate(ctx, cfg.DatabaseURL)
		if err != nil {
			return fmt.Errorf("the backup was restored, but migrating it failed: %w", err)
		}
		defer migrated.Close()
		if err := store.Audit(ctx, migrated, store.Event{Action: "backup.restore", TargetType: "backup", TargetID: or(*from, *file),
			Data: map[string]any{"by": "agenthall-server restore"}}); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "restored; start the server")
		return nil
	}())
}

// openBackup opens s3://bucket/key with the artifact store's credentials, or a local file.
func openBackup(ctx context.Context, from, file string, o objects.S3Options) (io.ReadCloser, error) {
	if file != "" {
		return os.Open(file)
	}
	u, err := url.Parse(from)
	if err != nil || u.Scheme != "s3" || u.Host == "" || strings.Trim(u.Path, "/") == "" {
		return nil, errors.New("--destination-url must be s3://bucket/key")
	}
	o.Bucket = u.Host
	b, err := objects.NewS3(ctx, o)
	if err != nil {
		return nil, err
	}
	return b.Get(ctx, strings.TrimPrefix(u.Path, "/"))
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
