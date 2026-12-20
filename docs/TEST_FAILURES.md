# Test failures: inventory and status

Snapshot of the long-standing test failures that kept showing up in every
server test run, what caused each one and how it was resolved. Started
2026-12-19, closed 2026-12-20 on branch `dev`.

## How the suite is run

- Unit suite: `go test -count=1 ./...` (no database; PostgreSQL tests skip).
- PostgreSQL integration tests: they run when `TELESRV_TEST_POSTGRES_DSN`
  points at a database whose name contains `test`; `testPool` migrates it
  itself. Packages that use it: `internal/store/postgres`, `internal/rpc`,
  `internal/loadtest`, `internal/app/serverstats`, `cmd/telesrv-admin`.
  Run them one package at a time (`-p 1`): they share the database and some
  tests expect tables they own to be empty (for example the gif catalog).

  ```
  export TELESRV_TEST_POSTGRES_DSN="postgres://postgres@127.0.0.1:<port>/owpgtest?sslmode=disable"
  go test -count=1 -p 1 -timeout 40m ./internal/store/postgres/ ./internal/rpc/ \
      ./internal/loadtest/ ./internal/app/serverstats/ ./cmd/telesrv-admin/
  ```

  Any throwaway PostgreSQL 17 works (the embedded-postgres binaries, with
  `initdb -A trust` and `postgres -c fsync=off -c max_connections=300`).
- Most failures below were seen on Windows; a few are Windows-only (clock
  resolution, no POSIX file modes).

## Status

All tests that failed at the start are fixed; nothing is open. The last
full runs (unit suite, and the five PostgreSQL packages on a fresh database
and again on the reused database) pass.

Only `TestInspectContentCatchesEvasions` used to be known as flaky; it was a
real inspector gap and is fixed (see below).

Cause legend: **test** = the test was stale (production behaviour changed
on purpose, usually with the gramsrv merge 21a085658, and the test was not
updated); **bug** = a real server bug; **env** = Windows/environment only.

### Unit suite (no database)

| Test | Package | Cause | Fixed in |
|---|---|---|---|
| TestProcessCPUSecondsAvailable | cmd/telesrv | bug (Windows only): process CPU seconds were computed from FILETIME as a timestamp, always negative, so the metric was never reported on Windows | f97bd9b26 |
| TestEmailSignupChangePhoneRoutesCodeToDecodedEmail | internal/app/account | test double: the in-memory ChangePhone lost the signup-email move in the gramsrv merge; PostgreSQL was always right | e817cb586 |
| TestGifBotFailsFastOnMissingDocument | internal/app/bots | test: @gif deliberately skips a catalog entry whose document is gone | 33061a44c |
| TestSearchHidesMarksbotWhenThirdPartyVerificationHidden | internal/app/contacts | test: memory store already seeds @marksbot; the test added a second copy | 55d5a9078 |
| TestInspectContentCatchesEvasions (flaky, ~30%) | internal/app/files | bug: random bytes behind JPEG/RAR5/MP4/PNG headers sometimes passed upload inspection; test data now deterministic | c58028fc0 |
| TestOfflineMutationJournalPersistsMessagesAndActions, TestClientStateRoundTripLocksSeededChannelIdentity, TestWriteStartupReportOwnerOnly | internal/loadharness | env: Windows has no 0600 file mode | 9572b7af1 |
| TestRPCDeliveryHookExecutorBoundsAdmissionWithoutBlockingDelivery | internal/mtprotoedge | env: Windows monotonic clock tick made the hook duration 0 | 428340369 |
| TestLoginRegisterFlow | internal/mtprotoedge | test: app config hash is the seed hash plus overlay offsets | 72febf4a2 |
| TestBotManagementRPCFlow (60 s hang) | internal/mtprotoedge | test: default menu button needs inputUserEmpty since 82976cf7f | 530bd6975 |
| TestReadModelChangeListenerRoutesUserCollectiblePhone, TestReadModelChangeListenerRoutesLogicalUserDeletionAsCoarseInvalidation | internal/store/postgres | test: collectible-phone fact cache never came with the merge | f25f59754 |

### PostgreSQL integration tests (`internal/store/postgres`)

| Test | Cause | Fixed in |
|---|---|---|
| TestAccountLifecycleScheduleCancelAndTombstonePostgres | test: wrote the `collectible_phones` table, which owpengram never had | 34b8a6ea1 |
| TestGifCatalogCapacityIsAtomic | bug: concurrent creates could push the gif catalog past 50 entries (count and insert were not atomic); test read gramsrv's `gif_catalog_capacity` table | e65ed2217 |
| TestPhoneChangeStoreUpdatesUserWithoutPTSPostgres | test: invalid phone numbers; stale pts expectation | ce6199400 |
| TestAuthSignUpWritesOfficialLoginMessagePostgres, TestAuthSendCodeOfficialLoginMessagePreservesReadWatermarkBeforeSignInPostgres | test: invalid numbers; the welcome message after sign-in | bbd77d5c3 |
| TestLoginCodeDeliveryPostgresDifferentUsersDoNotRewriteOfficialIdentity, TestLoginCodeDeliveryPostgresSurvivesCompiledOfficialUsernameChange | test: 777000 has no compiled username any more | 6287e5825 |
| TestLangPackSeedFillVersionsPostgres | test: telegram.org links go to the site URL, not the public link root | a28fa9ff7 |
| TestAccountSettingsRoundTripPostgres | test: authorization TTL is normalized to 180 days | 708223fe2 |
| TestBotVerificationIconCataloguePostgres (and two sibling update checks) | env: Windows clock did not move between two writes | 263bf08b9 |
| TestChannelDifferenceValidCursorBeforeRowCacheInvalidationPostgres | bug: getChannelDifference rejected a valid new pts as PERSISTENT_TIMESTAMP_INVALID while the channel row cache was stale | da7dc9987 |
| TestChannelStoreSendMessageViaBotIDSurvivesReadPaths | test: a replay with changed content is RANDOM_ID_DUPLICATE (request fingerprint) | 2ec9cebef |
| TestChannelStoreEditMemberRank | test: a self-join records the member as their own inviter | 819034368 |
| TestChannelStoreDeleteHistoryForEveryoneBatchesHugeMaxID | test: channel events start after InitialChannelPts (create event is pts 2) | a7fddf72d |
| TestDeleteExpiredChannelUpdateEventsContinuesPastCandidatePagePostgres | test: same pts baseline | a7fddf72d |
| TestDeleteExpiredChannelUpdateEventsIsolatesGapAndContinuesPostgres | test: same pts baseline (the injected "gap" was no gap); also tripped over channel 0, see next row | a7fddf72d |
| TestChannelStoreCreateChannelRecoversFromStaleIDCounter | bug (defensive) + test: on a fresh database the stale counter handed out id 0 and a channel 0 was created and left behind | 10f32498c |
| TestFeedForYouStoreIntegration | test: For You needs channels with an avatar (quality gates 2a204f92d) | 73c5c1b4a |
| TestPlainPrivateSendHotPathDurableFactsAndQueryCount | test: the hot path has a separate dispatch-outbox fence statement (6 queries, not 5) | 1503a2fb6 |

## Commits that change production behaviour

- f97bd9b26: Windows process CPU metric (Windows hosts only).
- c58028fc0: upload content inspection is stricter for fake JPEG/RAR5/MP4/PNG
  headers. Checked against 10,017 real local files with no false positives.
- e65ed2217: gif catalog creates are serialized by an advisory lock.
- da7dc9987: getChannelDifference re-reads a cached channel before calling a
  newer cursor invalid.
- 10f32498c: the channel id allocator never uses an id <= 0 (unreachable with
  the production allocators).

Everything else is test-only.

## If a new failure shows up

Check first whether production behaviour changed on purpose (`git log -S` on
the asserted value): most of these were tests merged from gramsrv against
behaviour owpengram had already changed. Leftover rows from earlier runs can
also break tests that scan global tables; rerun on a fresh database before
blaming a change.
