# Files

DemonWare lobby service 10, the storage service (`bdStorage`): player files,
used by WWE trades. Named `files` so it doesn't shadow `internal/storage`.

| Task | Request | Reply |
| --- | --- | --- |
| 1 | upload(u8, bool flag, string name, bool private, blob data) | u64 file id |
| 2 | update data(u8, u64 file, blob data) | — |
| 3 | update params(u8, u64 file, string name, bool private) | — |
| 4 | remove(u8, u64 file) | — |
| 5 | download(u8, u64 file) | size, file info, data |
| 7 | list by user(u8, u64 user, u32 offset, u16 count) | entries |
| 8 | list by publisher | none |

A file must fit in one gateway frame (60000 bytes). Files are per title.
No options. Composed by WWE and OutRun.

Tests: `tests/games/svr2007` (storage), `tests/storage` (scope).
