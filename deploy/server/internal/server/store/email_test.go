// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"testing"

	"minzo.dev/minzo/internal/server/store"
	"minzo.dev/minzo/internal/server/store/storetest"
)

// TestEmailSettingsSeedOnce proves the one-time env import never undoes a later change: once the row
// is written (by the import or by an admin), InitEmailSettingsFromEnv does nothing, so a restart
// cannot bring a cleared host back.
func TestEmailSettingsSeedOnce(t *testing.T) {
	db := storetest.New(t)

	es, err := store.GetEmailSettings(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if es.Host != "" || es.Initialized {
		t.Fatalf("a fresh row is %+v; want empty and uninitialized", es)
	}

	// The first startup imports the environment.
	imported, err := store.InitEmailSettingsFromEnv(ctx, db,
		store.EmailSettings{Host: "smtp.one", Port: 25, TLS: "none", From: "a@b", Username: "u"}, []byte("sealed-one"))
	if err != nil {
		t.Fatal(err)
	}
	if !imported {
		t.Fatal("the first import did not run")
	}

	// An admin turns email off in the UI.
	if err := store.UpdateEmailSettings(ctx, db, store.EmailSettings{Host: "", Port: 587, TLS: "starttls"}, 0); err != nil {
		t.Fatal(err)
	}

	// A later startup must not re-import the environment over that change.
	imported, err = store.InitEmailSettingsFromEnv(ctx, db,
		store.EmailSettings{Host: "smtp.two", Port: 2525, TLS: "tls", From: "c@d"}, []byte("sealed-two"))
	if err != nil {
		t.Fatal(err)
	}
	if imported {
		t.Error("the environment was re-imported after the host was cleared")
	}
	if es, _ := store.GetEmailSettings(ctx, db); es.Host != "" {
		t.Errorf("the host came back as %q", es.Host)
	}
}

// TestEmailPassword covers the write-only password: a value is kept, nil clears it.
func TestEmailPassword(t *testing.T) {
	db := storetest.New(t)
	if _, err := store.InitEmailSettingsFromEnv(ctx, db, store.EmailSettings{Host: "smtp", Port: 587, TLS: "starttls", From: "a@b"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.SetEmailPassword(ctx, db, []byte("sealed"), 0); err != nil {
		t.Fatal(err)
	}
	if es, _ := store.GetEmailSettings(ctx, db); !bytes.Equal(es.PasswordEnc, []byte("sealed")) {
		t.Errorf("stored password = %q", es.PasswordEnc)
	}
	// Saving the non-secret fields keeps the password.
	if err := store.UpdateEmailSettings(ctx, db, store.EmailSettings{Host: "smtp", Port: 465, TLS: "tls", From: "a@b"}, 0); err != nil {
		t.Fatal(err)
	}
	if es, _ := store.GetEmailSettings(ctx, db); !bytes.Equal(es.PasswordEnc, []byte("sealed")) {
		t.Errorf("password lost on a settings save: %q", es.PasswordEnc)
	}
	// Clearing it removes authentication.
	if err := store.SetEmailPassword(ctx, db, nil, 0); err != nil {
		t.Fatal(err)
	}
	if es, _ := store.GetEmailSettings(ctx, db); len(es.PasswordEnc) != 0 {
		t.Errorf("password not cleared: %q", es.PasswordEnc)
	}
}
