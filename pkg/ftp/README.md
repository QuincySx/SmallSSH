# pkg/ftp

Standalone pure-Go FTP and FTPS client engine built solely on the Go standard library (zero external or internal dependencies).

## Supported Features
- Plain FTP (`TLSNone`), Explicit FTPS (`AUTH TLS` + `PBSZ 0` + `PROT P`), and Implicit FTPS (TLS on port 990)
- SHA-256 leaf certificate fingerprint pinning & TOFU probing (`ProbeCertificate`)
- Custom `DialContext` for HTTP/SOCKS5 proxies or SSH relays
- `EPSV` with automatic `PASV` fallback (always dialing the control host for NAT safety)
- `MLSD` / `MLST` with automatic fallback to `LIST` (POSIX `ls -l` and Windows/DOS formats)
- UTF-8 (`OPTS UTF8 ON`), binary transfers (`TYPE I`), resumable `RETR`/`STOR` (`REST` / `APPE`), `MKD`, `DELE`, `RMD`, `RNFR`/`RNTO`, `SITE CHMOD`, and `NOOP`
