# Test Suite

Summary of tests covering `webtyp.com/dbsync`.

## Test Inventory

| Test | Rule |
|---|---|
| [TestQueue_StoresTheOperationAsText](../tests/typed_ops_test.go) | Offline write queues mutation storing `Operation.String()`. |
| [TestQueue_PushUsesTheStoredOperation](../tests/typed_ops_test.go) | Push to server parses stored operation and calls the REST endpoint. |
| [TestQueue_OldFormatGoesToTheTray](../tests/typed_ops_test.go) | Unparseable old operation format is rejected to tray without push. |
| [TestOffline_ReadNeverQueues](../tests/typed_ops_test.go) | Local read operation answers from local database without queuing. |
| [TestHarvest_CrudWiringErrorStopsClient](../tests/harvest_wiring_test.go) | Module wiring failure during harvest returns error and stops client. |
| [TestMigrate_CreatesTablesInForeignKeyOrder](../tests/migrate_test.go) | Migrate creates this repo's tables in foreign-key order |
| [TestServer_PublishesHeadOnChange](../tests/dbsync_test.go) | Server publishes head update when change log advances. |
| [TestServer_EventsNeedSession](../tests/dbsync_test.go) | SSE events endpoint requires authenticated session. |
| [TestClient_OpenRequiresRecords](../tests/dbsync_test.go) | Opening client requires records container. |
| [TestClient_PullPutsRowsInRecords](../tests/dbsync_test.go) | Client pull saves server rows into local records. |
| [TestBootstrapCopiesOnlyTheUsersRows](../tests/dbsync_test.go) | Initial bootstrap downloads only rows matching user scope. |
| [TestOnlineWriteIsLocalAtOnceThenOnTheServer](../tests/dbsync_test.go) | Online write applies locally first then delivers to server. |
| [TestOfflineWriteIsDeliveredWhenTheServerComesBack](../tests/dbsync_test.go) | Offline write queues locally and delivers upon reconnection. |
| [TestLostAnswerIsAnsweredOnce](../tests/dbsync_test.go) | Idempotent retry answers without reapplying mutation. |
| [TestRejectedWriteIsUndoneLocallyAndListed](../tests/dbsync_test.go) | Server rejection rolls back local write and records in tray. |
| [TestRejectedUpdateRestoresTheServersRow](../tests/dbsync_test.go) | Server update rejection restores original server state. |
| [TestPullAppliesCreatesDeletesAndScopeChanges](../tests/dbsync_test.go) | Pull reconciles creations, deletions, and scope adjustments. |
| [TestPullPagesPastFilteredChanges](../tests/dbsync_test.go) | Pull paginates through intermediate changes. |
| [TestPullWaitsForPush](../tests/dbsync_test.go) | Pull sequence waits for pending push to settle. |
| [TestEpochChangeResendsToAStandbyThatMissedIt](../tests/dbsync_test.go) | Epoch change resends to a standby that missed it. |
| [TestSecondTabIsRefused](../tests/dbsync_test.go) | Opening client in multiple tabs is prevented. |
| [TestFirstRunNeedsTheServer](../tests/dbsync_test.go) | First client initialization requires reachable server. |
| [TestOnlyDeclaredOperationsRunOffline](../tests/dbsync_test.go) | Only modules with declared operations run offline. |
| [TestUnsupportedScopeOperatorAnswers500](../tests/dbsync_test.go) | Unsupported scope filter operator returns 500 error. |
| [TestFieldsSendOnlyTheChosenColumns](../tests/dbsync_test.go) | Field filtering transfers only selected columns. |
| [TestUnknownFieldAnswers500](../tests/dbsync_test.go) | Unknown field in rule returns 500 error. |
| [TestOfflineFileIsUploadedWhenTheServerComesBack](../tests/files_test.go) | a file taken offline is on the device at once and reaches the server with the same id, type and size |
| [TestResentFileIsStoredOnce](../tests/files_test.go) | a resent upload is stored once (Idempotency-Key) |
| [TestFetchFileReadsTheDeviceFirst](../tests/files_test.go) | a file this device created is read from the device with the server down |
| [TestDailyTableLeavesWhatTheServerNoLongerSends](../tests/daily_test.go) | a row out of scope stays the same day and leaves on the next date |
| [TestDailyNeedsAZone](../tests/daily_test.go) | Daily without Zone is refused at Open |
| [TestStatusTellsWhetherTheBrowserKeepsTheData](../tests/daily_test.go) | Status.Persisted is the browser's answer |
| [TestLastSyncMovesOnlyWhenEverythingWasSent](../tests/daily_test.go) | LastSync moves only after a sync with nothing pending |
| [TestAnonymousAnswerKeepsTheWrite](../tests/anonymous_test.go) | a write the server cannot attribute (401) waits on the device |
| [TestSignedWriteCarriesItsSignature](../tests/signature_test.go) | a write signed when written is sent with the signature of its exact request |
| [TestSignedFileCarriesItsSignature](../tests/signature_test.go) | an offline photo is signed over its query and bytes |
| [TestUnsignedWriteIsKeptAndSaysSo](../tests/signature_test.go) | a write that cannot be signed stays queued, says so, and goes with the session |
| [TestTabLockIsTakenOnce](../frontend/frontend_test.go) | one tab owns the device: a second lock request is refused |
| [TestDeliverSendsAnotherPersonsQueue](../tests/deliver_test.go) | another person's queue goes out with its signatures, no lock, no session |
| [TestDeliverOnAnEmptyDatabase](../tests/deliver_test.go) | a database the device never registered has nothing to send |
| [TestDeviceMintsOnTheServersClock](../tests/clock_test.go) | a device with its clock off mints its writes on the server's time |
| [TestTrimmedLogMakesTheDeviceCopyAgain](../tests/retention_test.go) | trimmed log triggers recopy and removes deleted rows from device and page |
| [TestDeviceForgetsItsOldVersions](../tests/retention_test.go) | device prunes old crud.Version rows after the redelivery window |
| [TestDailyTablesFollowAChangeTheSameDay](../tests/daily_test.go) | a pulled change in a daily table refreshes daily tables the same day |
| [TestCloseWaitsForTheSyncInFlight](../tests/close_test.go) | Close waits for an in-flight sync to finish before returning |
| [TestNothingIsSentAfterClose](../tests/close_test.go) | a pending signal does not start a new sync after Close |
| [TestLocalModels_IncludesEveryInternalTable](../tests/local_models_test.go) | LocalModels registers every internal table queried by Open and its dependencies |
| [TestDeliverStripsServerOnlyFieldsOnCreate](../tests/server_only_test.go) | offline create strips ServerOnly non-PK fields before sending to the server |
| [TestDailyTableLeavesRecordsOnlyWhenShown](../tests/daily_test.go) | a row leaving a daily device table leaves Records only when the table is in Shown |
| [TestPullOutOfScopeLeavesRecordsOnlyWhenShown](../tests/daily_test.go) | a row pulled out of scope leaves Records only when its table is in Shown |
| [TestPullServerDeleteRemovesFromAllScreens](../tests/daily_test.go) | a real server delete removes the row from Records even when its table is not in Shown |
| [TestSendFile_SameRecordAsFieldsAndIntoStripsServerOnly](../tests/files_test.go) | SendFile with the same record as fields and into does not send ServerOnly fields in FileSend.Query |
| [TestSyncThenAnswersOnceTheCopyCaughtUp](../tests/dbsync_test.go) | SyncThen answers only once a row the server just wrote is on the device |
| [TestDeviceFiles_Conformance](../tests/device_files_test.go) | DeviceFiles passes the files conformance suite |
| [TestDeviceFiles_SurviveAReload](../tests/device_files_test.go) | a file kept by DeviceFiles is read by a new store over the same database (a reload) |
