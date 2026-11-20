# ADR 0055: The backup file is format 2, Minzo throughout, and the reader accepts format 1

> Status: Accepted 2026-11-20. Amends [ADR 0047](0047-database-backup-and-restore.md).

## Context

ADR 0047 gave the backup file a magic, an HPKE `info`, two key text prefixes, an HMAC label behind
the master key fingerprint, an object-key suffix and a destination probe, and every one of them
named AgentHall. The product is now Minzo Dev, so those strings name something that no longer
exists.

Most of them are not labels. The magic is matched byte for byte by the reader, the `info` is part
of the sealing of the file key, the prefixes are the text form of a key an operator holds in a
file, and the HMAC label's output is written into each header and recompared on restore. Renaming
any of them in place would make every backup already taken unreadable, or a key file unparsable, or
an old backup report a master key its server never had. The file therefore gets a version.

## Decision

New backups are **format 2**. Every cryptographic input is Minzo, and the format 1 values stay in
the code under a `V1` name, because the reader needs them:

| Where | Format 1 | Format 2 | Role |
|---|---|---|---|
| `crypt.go` magic | `AGENTHALL-BACKUP\n` | `MINZO-BACKUP\n` | the file's first bytes; the reader matches them whole |
| `Header.Format` | `1` | `2` | the version in the cleartext header |
| HPKE `info` | `agenthall backup v1\n` | `minzo backup v2\n` | prepended to the header JSON when the file key is sealed. The wrong `info` and the file key does not unseal at all |
| public key text | `agenthall-backup-public:` | `minzo-backup-public:` | the text form of the X25519 public key a job stores |
| private key text | `agenthall-backup-private:` | `minzo-backup-private:` | the text form of the private key an operator keeps offline |
| master key HMAC label | `agenthall backup master key fingerprint` | `minzo backup master key fingerprint` | the fixed label behind `MasterKeyFingerprint`, whose output each header carries and a restore recomputes |
| object key suffix | `.agenthall-backup` | `.minzo-backup` | the stored object's name |
| destination probe | `.agenthall-probe` | `.minzo-probe` | the write-then-delete reachability test on a destination |

**The reader accepts both formats.** `readMagic` reads the shorter magic first and extends it only
when it does not match, so either magic is recognised on a plain `io.Reader`. The format the magic
names then decides the HPKE `info` (`infoFor`), so a format 1 file is unsealed under the format 1
`info`. The magic sits outside the HPKE `info` and outside the chunks' additional data, so nothing
else binds it to the header: `ReadHeader` refuses a file whose magic and `Format` disagree rather
than reading it as whichever of the two would open. That mismatch is a lever for an attacker, not
a legacy case, and a file carrying an unknown `Format` is refused by the same check.

**Key files keep working.** An X25519 key is the same bytes under either prefix, so `ParsePublic`
and `ParsePrivate` accept both and say nothing about it; a key file written before the rename takes
a new format 2 backup and restores one. `GenerateKey` and `EncodePublic` mint the new prefix, and
the errors of `ParsePublic` and `ParsePrivate` name only the new prefix, because that is what
`minzo-server backup keygen` prints now.

**The master key fingerprint's label belongs to the format being judged**, not to the server:
`MasterKeyFingerprint(masterKey, format)` uses the format 1 label for a format 1 header and the
Minzo label for format 2. A single unconditional label would have been smaller code, and was
rejected: each format 1 header already holds the output of the old label, so judging those headers
with the new one would report every backup taken before the rename as made under a different
`CI_MASTER_KEY`, sending an operator to `--accept-master-key-mismatch` for a key that in fact
matches. `Service.header` passes the format it writes, `Check` passes the header's own format, and
there is no third call site.

**Nothing reads a destination by the object-key suffix.** A backup is fetched by the key its
`backup_runs` row records (`Prepare`, `live`), pruning deletes that same key, and the CLI takes an
explicit `--destination-url` or `--file`, so only new keys carry `.minzo-backup` and objects named
`.agenthall-backup` stay restorable with no dual-suffix matching anywhere. Existing rows are not
rewritten.

## Consequences

- Nothing to do on upgrade. Existing backups restore, from the UI and from
  `minzo-server restore`, and existing jobs keep their stored public key
  ([configuration.md](../configuration.md#upgrading-to-the-minzo-backup-format)).
- **The one thing that does not round-trip: an older server cannot read a format 2 backup.** It
  matches only the format 1 magic and fails with `not an AgentHall backup file`. So a rollback plan
  needs a backup taken *before* the upgrade; a backup taken after it is restorable only by this
  version or newer. A live restore's safety backup is format 2 too, which is the same constraint
  seen from the other side: rolling the server back after a live restore leaves that safety backup
  unreadable to the older image.
- An operator's bucket holds both suffixes after the upgrade. That is the normal state, and nothing
  lists or filters by either.
- The destination **Test** writes `.minzo-probe` instead of `.agenthall-probe`. A bucket policy or
  a local folder rule written against the old name needs the new one; both are a write and a delete
  of one small object under the destination's prefix.
- No format 3 is implied, and adding one is not free: it needs its own magic in `readMagic`, its
  `info` in `infoFor`, and its label in `MasterKeyFingerprint`, whose "anything but format 1" branch
  would then have to name format 2 explicitly rather than fall through.
- ADR 0047 and its text stay as history, including the strings it names and the
  `agenthall-server` command lines in it. Each ADR records the decision of its day.
