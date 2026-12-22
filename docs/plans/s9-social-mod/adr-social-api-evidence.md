# ADR-37 API evidence: Nakama runtime APIs and repo facts

Subtask `api-evidence` of task `adr-social`, plan `s9-social-mod`. Companion to the social ADR
(numbered ADR-37 per the run-lead note; ADR-36 belongs to `s9-extensibility`).

## Scope and method

- Version checked: `github.com/heroiclabs/nakama-common v1.47.0`, the version in
  `backend/nakama/go.mod:7` (hash in `backend/nakama/go.sum:3`).
- Source read: `C:\Users\duycu\go\pkg\mod\github.com\heroiclabs\nakama-common@v1.47.0`. Citations below
  abbreviate that root to `NC/`. Example: `NC/runtime/runtime.go:344`.
- Every signature is copied from the source. `NC/runtime/runtime.go` is the `Initializer` and
  `NakamaModule` interface file. `NC/rtapi/realtime.proto` holds the realtime messages. `NC/api/api.proto`
  holds the REST/RPC messages.
- `nakama-common` contains only interfaces and protos. Server behaviour (what the Nakama server does inside a
  call) is not in this module. Where a row depends on server behaviour, the Note column says
  "server behaviour, not verifiable in nakama-common". The implementation task must confirm those rows
  against a running Nakama before relying on them.
- Run no test. This file is a document only.

Legend: `yes` = present in v1.47.0 with the signature shown. `no` = absent from v1.47.0.

## 1. Realtime hooks (Initializer)

| API | Present | Exact signature | Cite | Note |
|-----|---------|-----------------|------|------|
| `RegisterBeforeRt` | yes | `RegisterBeforeRt(id string, fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error)) error` | `NC/runtime/runtime.go:344` (doc 337-343) | Intercepts a message from the client socket. Returning `nil` envelope disables that server functionality (doc, line 341). Returning an error rejects the message. `id` is the message name. |
| `RegisterAfterRt` | yes | `RegisterAfterRt(id string, fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, out, in *rtapi.Envelope) error) error` | `NC/runtime/runtime.go:352` (doc 347-351) | Runs asynchronously after the reply is sent (doc line 349). Cannot reject or change the message. |
| Rt message name `ChannelJoin` | yes | Envelope field `ChannelJoin channel_join = 3`; message `ChannelJoin {target, type, persistence, hidden}` | `NC/rtapi/realtime.proto:41`, `:160-180`; id string used in `NC/runtime/example_test.go:54` | `type` is `int32` and one of ROOM=1, DIRECT_MESSAGE=2, GROUP=3 (`realtime.proto:162-171`). `target` is the room name, the group id, or the DM user id. |
| Rt message name `ChannelMessageSend` | yes | Envelope field `ChannelMessageSend channel_message_send = 7`; message `{channel_id, content}` | `NC/rtapi/realtime.proto:49`, `:216-221` | `content` is a JSON string. The before-hook can inspect, rewrite or reject it. |
| Rt message name `ChannelMessageUpdate` | yes | Envelope field `channel_message_update = 8`; message `{channel_id, message_id, content}` | `NC/rtapi/realtime.proto:51`, `:224-231` | Needs its own before-hook, or a client can edit a filtered message into a bad one. |
| Rt message name `ChannelMessageRemove` | yes | Envelope field `channel_message_remove = 9`; message at `:234` | `NC/rtapi/realtime.proto:53`, `:234` | Listed for completeness. |
| Rt message name `ChannelLeave` | yes | Envelope field `channel_leave = 4`; message `{channel_id}` | `NC/rtapi/realtime.proto:43`, `:184` | Listed for completeness. |
| Rt message name `MatchmakerAdd` | yes | Envelope field `matchmaker_add = 19`; message `{min_count, max_count, query, string_properties, numeric_properties, count_multiple}` | `NC/rtapi/realtime.proto:73`, `:368-381` | Solo ticket. Has no `party_id` field. |
| Rt message name `MatchmakerRemove` | yes | Envelope field `matchmaker_remove = 21`; message `{ticket}` | `NC/rtapi/realtime.proto:77`, `:412` | Cancel a solo ticket. |
| Rt message name `PartyMatchmakerAdd` | yes | Envelope field `party_matchmaker_add = 45`; message `{party_id, min_count, max_count, query, string_properties, numeric_properties, count_multiple}` | `NC/rtapi/realtime.proto:125`, `:538-553` | This `party_id` is a Nakama realtime party id, not the repo storage party id. The two differ (section 5). |
| Rt message name `PartyMatchmakerRemove` | yes | Envelope field `party_matchmaker_remove = 46`; message `{party_id, ticket}` | `NC/rtapi/realtime.proto:127`, `:556-561` | Cancel a party ticket. |
| Rt hook id list | partial | `RtHookMessage` TS union lists `ChannelJoin`, `ChannelMessageSend`, `ChannelMessageUpdate`, `MatchmakerAdd`, `MatchmakerRemove`, `PartyMatchmakerAdd`, `PartyMatchmakerRemove`, `PartyCreate`, ... | `NC/index.d.ts:935` | Go `RegisterBeforeRt` takes a free string (`runtime.go:344`) and the Go example uses `"ChannelJoin"` (`example_test.go:54`). The Go source has no exhaustive list; the TS union is the only in-module list. The id string is the envelope message name in PascalCase. An unknown id is a server-side error, so the implementation must check it at plugin start. |
| `RegisterMatchmakerMatched` | yes | `RegisterMatchmakerMatched(fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, entries []MatchmakerEntry) (string, error)) error` | `NC/runtime/runtime.go:355` (comment line 354 is only "RegisterMatchmakerMatched") | The returned string is a match id. Source gives no further doc. Server behaviour, not verifiable in nakama-common: an empty string is understood to mean a relayed (non-authoritative) match, and a non-empty id is the match the clients join. The ADR must not depend on this; it may use the hook only to write a match record. |
| `MatchmakerEntry` fields | yes | `GetPresence() Presence`, `GetTicket() string`, `GetProperties() map[string]interface{}`, `GetPartyId() string`, `GetCreateTime() int64` | `NC/runtime/runtime.go:935-941` | `GetPartyId()` is the Nakama realtime party id, empty for solo entries. `GetProperties()` merges string and numeric properties. `Presence` carries `GetUserId()` and `GetSessionId()` (`runtime.go:928-931`). |
| `RegisterMatchmakerOverride` | yes | `RegisterMatchmakerOverride(fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, candidateMatches [][]MatchmakerEntry) (matches [][]MatchmakerEntry)) error` | `NC/runtime/runtime.go:358` | Alternative hook that can veto or reorder candidate matches. Not needed by the ADR. |
| `RegisterMatchmakerProcessor` | yes | `RegisterMatchmakerProcessor(fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, entries []MatchmakerEntry) (matches [][]MatchmakerEntry)) error` | `NC/runtime/runtime.go:361` | Replaces the built-in matching. Not needed by the ADR. |
| `MatchmakerAdd` as a NakamaModule method | **no** | none | grep of `NC/runtime/runtime.go` finds no `MatchmakerAdd` method | The server-side module cannot add or remove a ticket on behalf of a user. Tickets exist only through the client realtime socket (`MatchmakerAdd`, `PartyMatchmakerAdd`). Server rules on tickets must therefore live in `RegisterBeforeRt`. |
| `MatchmakerRemove` as a NakamaModule method | **no** | none | same grep | The server cannot cancel a ticket from a plugin function. A server-side timeout cannot call a remove method; it must reject at `MatchmakerAdd` (via a short `query` or property checks) or rely on the client sending `MatchmakerRemove`. See section 6. |
| Matchmaker errors | yes | `ErrMatchmakerQueryInvalid`, `ErrMatchmakerDuplicateSession`, `ErrMatchmakerIndex`, `ErrMatchmakerDelete`, `ErrMatchmakerNotAvailable`, `ErrMatchmakerTooManyTickets`, `ErrMatchmakerTicketNotFound` | `NC/runtime/runtime.go:188-194` | Useful for the ticket-rule tests. |
| `MatchCreate` | yes | `MatchCreate(ctx context.Context, module string, params map[string]interface{}) (string, error)` | `NC/runtime/runtime.go:1140` | Creates an authoritative Nakama match. The ADR does not use Nakama matches for gameplay (game servers own it), so this is a rejected path. |

## 2. Chat channels (NakamaModule)

| API | Present | Exact signature | Cite | Note |
|-----|---------|-----------------|------|------|
| `ChannelIdBuild` | yes | `ChannelIdBuild(ctx context.Context, sender string, target string, chanType ChannelType) (string, error)` | `NC/runtime/runtime.go:1239` | Builds the channel id string for room, DM or group. `ChannelType` is `Room`, `DirectMessage`, `Group` = 1, 2, 3 (`runtime.go:1066-1072`). Use it so the server never hand-builds an id. |
| `ChannelMessageSend` | yes | `ChannelMessageSend(ctx context.Context, channelID string, content map[string]interface{}, senderId, senderUsername string, persist bool) (*rtapi.ChannelMessageAck, error)` | `NC/runtime/runtime.go:1240` | Server-side send. Server behaviour, not verifiable in nakama-common: it does not pass through the `RegisterBeforeRt("ChannelMessageSend")` hook, which is why it is safe for system messages and why a filter must not rely on it. |
| `ChannelMessageUpdate` | yes | `ChannelMessageUpdate(ctx context.Context, channelID, messageID string, content map[string]interface{}, senderId, senderUsername string, persist bool) (*rtapi.ChannelMessageAck, error)` | `NC/runtime/runtime.go:1241` | Server-side edit. |
| `ChannelMessageRemove` | yes | `ChannelMessageRemove(ctx context.Context, channelId, messageId string, senderId, senderUsername string, persist bool) (*rtapi.ChannelMessageAck, error)` | `NC/runtime/runtime.go:1242` | Moderator delete of a message. |
| `ChannelMessagesList` | yes | `ChannelMessagesList(ctx context.Context, channelId string, limit int, forward bool, cursor string) (messages []*api.ChannelMessage, nextCursor string, prevCursor string, err error)` | `NC/runtime/runtime.go:1243` | Server-side history read for a report or audit. |
| `RegisterBeforeListChannelMessages` | yes | `RegisterBeforeListChannelMessages(fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, in *api.ListChannelMessagesRequest) (*api.ListChannelMessagesRequest, error)) error` | `NC/runtime/runtime.go:474` | Guards history reads: a client lists a party channel only if it is a member. |
| Built-in chat filter | **no** | none | no filter, profanity or word-list symbol in `NC/runtime/runtime.go` | Nakama has no profanity filter. The ADR must put a word list in the plugin and call it from the `ChannelMessageSend` and `ChannelMessageUpdate` before-hooks. |
| Built-in chat rate limit | **no** | none | no rate-limit symbol in `NC/runtime/runtime.go` | The plugin owns the per-user limit. Reuse the pattern in `backend/nakama/social/ratelimit.go` and `backend/nakama/auth/ratelimit.go`. |
| Built-in mute | **no** | none | no mute symbol | Mute is a plugin storage record checked in the before-hook (section 4). |
| Room/DM/group semantics | yes | `ChannelJoin.target` meaning by type | `NC/rtapi/realtime.proto:161-175` | Room = a name anyone can join; the plugin must gate it in `RegisterBeforeRt("ChannelJoin")` so a client cannot join an arbitrary room name. Group channel needs group membership (server behaviour). DM is 1:1. |

## 3. Moderation, sessions and bans (NakamaModule)

| API | Present | Exact signature | Cite | Note |
|-----|---------|-----------------|------|------|
| `UsersBanId` | yes | `UsersBanId(ctx context.Context, userIDs []string) error` | `NC/runtime/runtime.go:1099` | No expiry argument and no reason argument. A ban set here is permanent until `UsersUnbanId`. |
| `UsersUnbanId` | yes | `UsersUnbanId(ctx context.Context, userIDs []string) error` | `NC/runtime/runtime.go:1100` | Lifts the ban. The ADR needs a caller for timed lift (see gaps). |
| Ban expiry / timed ban | **no** | none | `UsersBanId` takes only `userIDs` (`runtime.go:1099`); no `RegisterBefore/After` hook exists for expiry, no scheduler in `runtime.go` | Nakama has no timed ban and no cron hook in this module. Expiry must be lazy: store `expires_at` in game-scoped storage and lift the ban when a login or gateway auth check finds it past. This is the gap the ADR design depends on. |
| Ban state readable | yes | `api.Account.disable_time` | `NC/api/api.proto:34` (message `Account`), `:48` (`disable_time = 7`) | Read via `AccountGetId` (`runtime.go:1087`). Banned users have a `disable_time`. Server behaviour, not verifiable in nakama-common: exact semantics of the field after unban. |
| `AccountGetId` / `UsersGetId` | yes | `AccountGetId(ctx context.Context, userID string) (*api.Account, error)`; `UsersGetId(ctx context.Context, userIDs []string, facebookIDs []string) ([]*api.User, error)` | `NC/runtime/runtime.go:1087`, `:1095` | `AccountGetId` returns the account that carries `disable_time`. |
| `SessionDisconnect` | yes | `SessionDisconnect(ctx context.Context, sessionID string, reason ...PresenceReason) error` | `NC/runtime/runtime.go:1137` | Closes one Nakama realtime socket session. Needs a session id, which the plugin gets from a `Presence`. It does not close a gateway TCP session. |
| `SessionLogout` | yes | `SessionLogout(userID, token, refreshToken string) error` | `NC/runtime/runtime.go:1138` | Invalidates a token pair. Requires the tokens, so it is no general "kick user". |
| `StreamUserKick` | yes | `StreamUserKick(mode uint8, subject, subcontext, label string, presence Presence) error` | `NC/runtime/runtime.go:1131` | Removes a presence from one stream (for example one channel stream). Does not close the socket. |
| `StreamUserList` / `StreamUserGet` / `StreamCount` | yes | `StreamUserList(mode uint8, subject, subcontext, label string, includeHidden, includeNotHidden bool) ([]Presence, error)` and siblings | `NC/runtime/runtime.go:1126`, `:1127`, `:1132` | Can find a user's presences to disconnect after a ban. |
| `PresenceReason` | yes | `PresenceReasonUnknown`, `Join`, `Update`, `Leave`, `Disconnect` | `NC/runtime/runtime.go:910-917` | Reason passed to `SessionDisconnect`. |
| Nakama-to-gateway push | **no** | none | `NakamaModule` has no Redis client or HTTP client method; `RegisterRpc` is inbound only (`runtime.go:334`) | A Nakama plugin cannot publish to Redis through the module API. It could open its own Redis client, which the ADR rejects (decision 3). The gateway pulls instead (section 7). |
| `RegisterBeforeAuthenticate*` hooks | yes | e.g. `RegisterBeforeAuthenticateDevice(fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, in *api.AuthenticateDeviceRequest) (*api.AuthenticateDeviceRequest, error)) error` | `NC/runtime/runtime.go:432` (also Apple 418, Custom 425, Email 438, Facebook 444, FacebookInstantGame 450, GameCenter 456, Google 462, Steam 468) | Already used by `backend/nakama/auth` (`backend/nakama/main.go:49-73`). Place for the lazy ban-expiry check on login. |
| `RegisterBeforeSessionRefresh` | yes | used in repo | `backend/nakama/main.go:76` | Already registered. Place for a ban recheck on token refresh. |
| `RegisterRpc` | yes | `RegisterRpc(id string, fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, payload string) (string, error)) error` | `NC/runtime/runtime.go:334` (doc 329-333) | Entry for the gateway server-to-server calls. Payload and return are JSON strings. |
| `http_key` server-to-server RPC path | outside nakama-common | `POST {nakama}/v2/rpc/<id>?http_key=<key>` with a JSON-encoded string body | not in `NC/`; repo use `backend/gateway/transfer/party.go:200`; server flag `backend/deploy/docker-compose.yml:343` (`--runtime.http_key`); gateway key lookup `backend/gateway/cmd/gateway/main.go:465` | Calls made with `http_key` run with no user session, so the RPC `ctx` has no `RUNTIME_CTX_USER_ID`. Server behaviour, not verifiable in nakama-common. Repo precedent: `party_get` (`backend/nakama/main.go:133-142`). |
| Runtime event hooks | yes | `RegisterEvent`, `RegisterEventSessionStart`, `RegisterEventSessionEnd` | `NC/runtime/runtime.go:882`, `:885`, `:888` | `fn func(ctx context.Context, logger Logger, evt *api.Event)`. Could log session start for mute/ban audit; not required. |

## 4. Storage (NakamaModule and hooks)

| API | Present | Exact signature | Cite | Note |
|-----|---------|-----------------|------|------|
| `StorageRead` | yes | `StorageRead(ctx context.Context, reads []*StorageRead) ([]*api.StorageObject, error)` | `NC/runtime/runtime.go:1160`; struct `:1043-1047` `{Collection, Key, UserID}` | Reads server-owned records (empty `UserID` = system owner). |
| `StorageWrite` | yes | `StorageWrite(ctx context.Context, writes []*StorageWrite) ([]*api.StorageObjectAck, error)` | `NC/runtime/runtime.go:1161`; struct `:1049-1057` `{Collection, Key, UserID, Value, Version, PermissionRead, PermissionWrite}` | `Version` gives the optimistic concurrency used by `social/party.go` (`"*"` create-only). `PermissionRead/Write = 0` hides a record from clients. |
| `StorageList` | yes | `StorageList(ctx context.Context, callerID, userID, collection string, limit int, cursor string) ([]*api.StorageObject, string, error)` | `NC/runtime/runtime.go:1159` | Lists one collection for one owner. Moderation audit needs a stable key scheme so an operator can page it. |
| `StorageDelete` | yes | `StorageDelete(ctx context.Context, deletes []*StorageDelete) error` | `NC/runtime/runtime.go:1163`; struct `:1059` | Cleanup of expired mute records. |
| `StorageIndexList` | yes | `StorageIndexList(ctx context.Context, callerID, indexName, query string, limit int, order []string, cursor string) (*api.StorageObjects, string, error)` | `NC/runtime/runtime.go:1164` | Needs a registered index. Candidate for a moderation-event cursor query. |
| `RegisterStorageIndex` | yes | `RegisterStorageIndex(name, collection, key string, fields []string, sortableFields []string, maxEntries int, indexOnly bool) error` | `NC/runtime/runtime.go:891` | Registers an index at plugin start. |
| `RegisterBeforeWrite/Read/List/DeleteStorageObjects` | yes | e.g. `RegisterBeforeWriteStorageObjects(fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, in *api.WriteStorageObjectsRequest) (*api.WriteStorageObjectsRequest, error)) error` | `NC/runtime/runtime.go:720` (Write), `:714` (Read), `:708` (List), `:726` (Delete) | Used today by `ledger.BeforeWriteStorageObjects` (`backend/nakama/main.go:125`). Block client writes to moderation collections. |
| Storage list via sort key for an event cursor | partial | `StorageList` returns records in key order with a cursor | `NC/runtime/runtime.go:1159` | Key order is the only ordering. A cursor by time needs a time-ordered key (for example a zero-padded sequence). Verify page order against a running Nakama. |

## 5. Friends and groups (hooks and NakamaModule)

| API | Present | Exact signature | Cite | Note |
|-----|---------|-----------------|------|------|
| `RegisterBeforeListFriends` | yes | `RegisterBeforeListFriends(fn func(..., in *api.ListFriendsRequest) (*api.ListFriendsRequest, error)) error` | `NC/runtime/runtime.go:480` | Request has `limit, state, cursor` (`NC/api/api.proto:675-682`): no game field, so the hook cannot scope by request. |
| `RegisterBeforeListFriendsOfFriends` | yes | `... in *api.ListFriendsOfFriendsRequest ...` | `NC/runtime/runtime.go:486` | Block or scope it. |
| `RegisterBeforeAddFriends` | yes | `RegisterBeforeAddFriends(fn func(ctx context.Context, logger Logger, db *sql.DB, nk NakamaModule, in *api.AddFriendsRequest) (*api.AddFriendsRequest, error)) error` | `NC/runtime/runtime.go:492` | `AddFriendsRequest` has `ids`, `usernames`, `metadata` (`NC/api/api.pb.go:1094-1101`). A client can send `metadata`; the hook can overwrite it with `{"game_id": ...}`. |
| `RegisterAfterAddFriends` | yes | `RegisterAfterAddFriends(fn func(..., in *api.AddFriendsRequest) error) error` | `NC/runtime/runtime.go:495` | Write the per-game friend edge after the add. |
| `RegisterBeforeDeleteFriends` | yes | `... in *api.DeleteFriendsRequest ...` | `NC/runtime/runtime.go:498` | Request: `ids`, `usernames` (`api.proto:348-353`). |
| `RegisterBeforeBlockFriends` | yes | `... in *api.BlockFriendsRequest ...` | `NC/runtime/runtime.go:504` | Request: `ids`, `usernames` (`api.proto:282-287`). |
| `RegisterBeforeImportFacebookFriends` | yes | `... in *api.ImportFacebookFriendsRequest ...` | `NC/runtime/runtime.go:510` | Another add path; block it. |
| Friend edge game field | **no** | `api.Friend` has `user`, `state`, `update_time`, `metadata` only | `NC/api/api.proto:410-428` | Nakama friends are global per account, not per game. Game scoping needs `metadata` plus plugin storage (ADR-33 D4). |
| `FriendsAdd` | yes | `FriendsAdd(ctx context.Context, userID string, username string, ids []string, usernames []string, metadata map[string]any) error` | `NC/runtime/runtime.go:1229` | Server-side add with metadata. |
| `FriendsList` | yes | `FriendsList(ctx context.Context, userID string, limit int, state *int, cursor string) ([]*api.Friend, string, error)` | `NC/runtime/runtime.go:1227` | Server-side list. |
| `FriendsDelete` | yes | `FriendsDelete(ctx context.Context, userID string, username string, ids []string, usernames []string) error` | `NC/runtime/runtime.go:1230` | |
| `FriendsBlock` | yes | `FriendsBlock(ctx context.Context, userID string, username string, ids []string, usernames []string) error` | `NC/runtime/runtime.go:1231` | |
| `FriendsOfFriendsList` | yes | `FriendsOfFriendsList(ctx context.Context, userID string, limit int, cursor string) ([]*api.FriendsOfFriendsList_FriendOfFriend, string, error)` | `NC/runtime/runtime.go:1228` | |
| `UsersGetFriendStatus` | yes | `UsersGetFriendStatus(ctx context.Context, userID string, userIDs []string) ([]*api.Friend, error)` | `NC/runtime/runtime.go:1097` | Check block state in the chat filter (whisper to a user who blocked the sender). |
| `RegisterBeforeCreateGroup` | yes | `RegisterBeforeCreateGroup(fn func(..., in *api.CreateGroupRequest) (*api.CreateGroupRequest, error)) error` | `NC/runtime/runtime.go:522` | `CreateGroupRequest` has `name, description, lang_tag, avatar_url, open, max_count` and **no `metadata` field** (`NC/api/api.proto:332-345`). A client cannot set group metadata, so the game id must be set by the server (see `GroupCreate`/`GroupUpdate`). |
| `RegisterAfterCreateGroup` | yes | `RegisterAfterCreateGroup(fn func(..., out *api.Group, in *api.CreateGroupRequest) error) error` | `NC/runtime/runtime.go:525` | After hook gets the new `api.Group` and can call `GroupUpdate` to stamp `metadata`. Not atomic with the create, so a group briefly exists without a game id. |
| `RegisterBeforeUpdateGroup` | yes | `... in *api.UpdateGroupRequest ...` | `NC/runtime/runtime.go:528` | `UpdateGroupRequest` has `group_id, name, description, lang_tag, avatar_url, open` (`api.proto:1103-1116`); no metadata. |
| `RegisterBeforeDeleteGroup` | yes | `... in *api.DeleteGroupRequest ...` | `NC/runtime/runtime.go:534` | |
| `RegisterBeforeJoinGroup` | yes | `RegisterBeforeJoinGroup(fn func(..., in *api.JoinGroupRequest) (*api.JoinGroupRequest, error)) error` | `NC/runtime/runtime.go:540` | `JoinGroupRequest` has only `group_id` (`api.proto:551-554`). Hook reads the group (`GroupsGetId`) and compares metadata game id with the caller's game. |
| `RegisterBeforeLeaveGroup` | yes | `... in *api.LeaveGroupRequest ...` | `NC/runtime/runtime.go:546` | |
| `RegisterBeforeAddGroupUsers` | yes | `RegisterBeforeAddGroupUsers(fn func(..., in *api.AddGroupUsersRequest) (*api.AddGroupUsersRequest, error)) error` | `NC/runtime/runtime.go:552` | `{group_id, user_ids}` (`api.proto:156-161`). |
| `RegisterBeforeBanGroupUsers` | yes | `... in *api.BanGroupUsersRequest ...` | `NC/runtime/runtime.go:558` | |
| `RegisterBeforeKickGroupUsers` | yes | `... in *api.KickGroupUsersRequest ...` | `NC/runtime/runtime.go:564` | Request at `api.proto:563`. |
| `RegisterBeforePromoteGroupUsers` / `Demote` | yes | `... in *api.PromoteGroupUsersRequest ...`, `... in *api.DemoteGroupUsersRequest ...` | `NC/runtime/runtime.go:570`, `:576` | |
| `RegisterBeforeListGroupUsers` | yes | `... in *api.ListGroupUsersRequest ...` | `NC/runtime/runtime.go:582` | Request at `api.proto:708`. |
| `RegisterBeforeListUserGroups` | yes | `... in *api.ListUserGroupsRequest ...` | `NC/runtime/runtime.go:588` | |
| `RegisterBeforeListGroups` | yes | `RegisterBeforeListGroups(fn func(..., in *api.ListGroupsRequest) (*api.ListGroupsRequest, error)) error` | `NC/runtime/runtime.go:594` | `ListGroupsRequest` has `name, cursor, limit, lang_tag, members, open` (`api.proto:692-707`, `api.pb.go:4310-4323`). No metadata filter. The hook can force the `name` to carry a game prefix, or block the call and serve a plugin RPC. |
| `Group` message fields | yes | `creator_id`, `metadata` (JSON string), `open`, `edge_count` | `NC/api/api.proto:471-` (`creator_id` `:475`, `metadata` `:483`, `open` `:487`) | Metadata is where the game id lives. |
| `GroupCreate` | yes | `GroupCreate(ctx context.Context, userID, name, creatorID, langTag, description, avatarUrl string, open bool, metadata map[string]interface{}, maxCount int) (*api.Group, error)` | `NC/runtime/runtime.go:1211` | Server-side create with `metadata`. Lets a plugin RPC create the group with the game id in one step. |
| `GroupUpdate` | yes | `GroupUpdate(ctx context.Context, id, userID, name, creatorID, langTag, description, avatarUrl string, open bool, metadata map[string]interface{}, maxCount int) error` | `NC/runtime/runtime.go:1212` | Only way to set metadata after create. |
| `GroupsGetId` | yes | `GroupsGetId(ctx context.Context, groupIDs []string) ([]*api.Group, error)` | `NC/runtime/runtime.go:1210` | Read metadata in the hooks above. |
| `GroupDelete` | yes | `GroupDelete(ctx context.Context, id string) error` | `NC/runtime/runtime.go:1213` | |
| `GroupUsersAdd` | yes | `GroupUsersAdd(ctx context.Context, callerID, groupID string, userIDs []string) error` | `NC/runtime/runtime.go:1216` | |
| `GroupUsersKick` | yes | `GroupUsersKick(ctx context.Context, callerID, groupID string, userIDs []string) error` | `NC/runtime/runtime.go:1218` | Remove a moderated user from a guild. |
| `GroupUsersBan` / `Promote` / `Demote` | yes | `GroupUsersBan(ctx, callerID, groupID string, userIDs []string) error` etc. | `NC/runtime/runtime.go:1217`, `:1219`, `:1220` | |
| `GroupUsersList` | yes | `GroupUsersList(ctx context.Context, id string, limit int, state *int, cursor string) ([]*api.GroupUserList_GroupUser, string, error)` | `NC/runtime/runtime.go:1221` | Member check for a guild channel. State enum `SUPERADMIN=0` and up: `NC/api/api.pb.go:276-282`. |
| `GroupsList` | yes | `GroupsList(ctx context.Context, name, langTag string, members *int, open *bool, limit int, cursor string) ([]*api.Group, string, error)` | `NC/runtime/runtime.go:1222` | Server-side list. No metadata filter, so game scoping filters the result in plugin code. |
| `UserGroupsList` | yes | `UserGroupsList(ctx context.Context, userID string, limit int, state *int, cursor string) ([]*api.UserGroupList_UserGroup, string, error)` | `NC/runtime/runtime.go:1224` | Find the guild of a user within one game. |
| `GroupUserJoin` / `GroupUserLeave` | yes | `GroupUserJoin(ctx context.Context, groupID, userID, username string) error`; `GroupUserLeave(...)` | `NC/runtime/runtime.go:1214`, `:1215` | |
| Native per-game group or friend scoping | **no** | none | no game or tenant field in `api.Group` (`api.proto:471-`), `api.Friend` (`api.proto:410-428`) or any request above | Nakama is single-tenant. ADR-33 D4 data-under-B naming applies to storage only. Groups and friend edges need a plugin convention (metadata plus before-hooks). |

## 6. Notifications, parties and the matchmaker timeout

| API | Present | Exact signature | Cite | Note |
|-----|---------|-----------------|------|------|
| `NotificationSend` | yes | `NotificationSend(ctx context.Context, userID, subject string, content map[string]interface{}, code int, sender string, persistent bool) error` | `NC/runtime/runtime.go:1145` | Tell a user "you are muted until ...". |
| `NotificationsSend` | yes | `NotificationsSend(ctx context.Context, notifications []*NotificationSend) error` | `NC/runtime/runtime.go:1147` | Bulk variant. |
| `PartyList` | yes | `PartyList(ctx context.Context, limit int, open *bool, showHidden bool, query, cursor string) ([]*api.Party, string, error)` | `NC/runtime/runtime.go:1245` | Lists Nakama realtime parties, a different thing from the repo's storage-backed party (below). |
| Server-side matchmaker ticket timeout | **no** | none | no ticket, timeout or TTL symbol in `NC/runtime/runtime.go`; no `MatchmakerRemove` method (section 1) | Nakama has no per-ticket server timeout in this module. The server config has matchmaker intervals (server behaviour, not verifiable in nakama-common). The ADR timeout must be a plugin rule (expire the match record, reject stale entries in `RegisterMatchmakerMatched`) plus the client sending `MatchmakerRemove`. |
| Party leader / size check at ticket time | partial | `RegisterBeforeRt("PartyMatchmakerAdd")` receives `party_id` | `NC/rtapi/realtime.proto:538-553` | The hook can read the realtime party but `NakamaModule` has only `PartyList` (`runtime.go:1245`); no `PartyGet` or member-list method was found by grep. The repo's own party (storage-backed) is the source of truth for leader and size, read with `StorageRead`. |

## 7. What is NOT available (the gaps the ADR design rests on)

1. **No timed ban.** `UsersBanId(ctx, userIDs)` has no expiry (`NC/runtime/runtime.go:1099`). No hook or scheduler lifts a ban. Design: store `expires_at` in game-scoped storage, lift lazily in the auth before-hooks and in the gateway-facing check.
2. **No built-in chat filter, rate limit or mute.** Nothing in `NC/runtime/runtime.go`. The plugin owns all three in the `ChannelMessageSend` and `ChannelMessageUpdate` before-hooks.
3. **No server-initiated matchmaker ticket add, remove or timeout.** No `MatchmakerAdd`/`MatchmakerRemove` method on `NakamaModule`.
4. **No Nakama-to-Redis or Nakama-to-gateway push.** The module exposes no outbound channel except what a plugin opens itself.
5. **No per-game scoping for groups, friends or chat rooms.** No game field on `api.Group`, `api.Friend`, `CreateGroupRequest`, `UpdateGroupRequest` or `ChannelJoin`.
6. **No client-settable group metadata.** `CreateGroupRequest` and `UpdateGroupRequest` have no `metadata`; only server calls (`GroupCreate`, `GroupUpdate`) set it.
7. **No exhaustive Go list of rt hook ids.** Only the TS union at `NC/index.d.ts:935`.

## 8. Repo facts (file:line)

Paths are relative to `backend/` of this worktree.

### 8.1 Kick event and `session_superseded`

| Fact | Cite |
|------|------|
| Logical kick stream name `KickEventStream = "kick"`, concrete Redis key `events:kick` | `shared/constants/keys.go:18` |
| Event type constant `EventSessionSuperseded = "session_superseded"` | `shared/constants/keys.go:21` |
| Gateway-to-gateway stream `GatewayKickStream = "gateway_kick"` and `EventGatewaySuperseded = "gateway_superseded"` | `shared/constants/keys.go:25`, `:28` |
| Go payload struct `SessionSupersededEvent {user_id, server_id, jti, old_gateway, new_gateway, old_session_token, game_id}` | `gateway/server/kick.go:13-24` |
| `game_id` field "absent means constants.DefaultGameID; publishers always include it" | `gateway/server/kick.go:21-23` |
| Game-server publish on `events:kick` with `Type: constants.EventSessionSuperseded` | `gateway/server/kick.go:50-67` |
| Gateway-to-gateway publish (carries `old_session_token`) | `gateway/server/kick.go:78-85`; payload built at `:35-42` |
| Publisher call site on duplicate login | `gateway/server/server.go:1008` (inside `handleAuth`, starts `:913`) |
| Gateway-side consumer of `gateway_superseded` (matches `old_gateway == own id`) | `gateway/server/kick_consumer.go:110-130` |
| C# payload record `SessionSupersededPayload` and constant `session_superseded` | `gameserver-dotnet/GameServer/Events/KickEvents.cs:20`, `:48` |
| C# consumer reads `events:kick` through group `gs:{server_id}` | `gameserver-dotnet/GameServer/Events/RedisKickConsumer.cs:51`; contract text `gameserver-dotnet/docs/API.md:93-125` |
| Consumer kicks only the connection holding exactly the event's `jti`; `user_id`, `server_id`, `jti` are mandatory | `gameserver-dotnet/docs/API.md:104-107`, `:122-125` |
| ADR text for the kick stream and its payload rule | `docs/ARCHITECTURE-DECISIONS.md:2848` (ADR-20) |

Consequence for the ADR: a moderation kick can reuse `session_superseded` with no new field by publishing the live session's own `server_id` and `jti` (and `game_id`), the same shape the duplicate-login path publishes at `gateway/server/kick.go:54-60`.

### 8.2 `EnterWorldRequest.party_id`

| Fact | Cite |
|------|------|
| Proto field: `string party_id = 2;` in `EnterWorldRequest` (message at `:234`, `map_id = 1` at `:235`) | `shared/proto/wire.proto:234-236` |
| Proto doc: empty means a map server, non-empty means a dungeon instance for this party; the gateway verifies membership against Nakama once per entry (ADR-26 decision 3) | `shared/proto/wire.proto:222-233` |
| Go struct `EnterWorldRequest {MapID, PartyID (json party_id,omitempty), CharacterID}` | `shared/messages/messages.go:310-315` (field `PartyID` at `:312`) |
| Proto codec maps `PartyId` both ways | `shared/messages/proto.go:45`, `:47` (encode), `:168` (decode) |
| Gateway branch: non-empty `PartyID` goes to `assignDungeon`, else the map flow | `gateway/server/server.go:1294-1301` |
| `assignDungeon` requires `dungeonIndex` and `partyMembers`, else returns not-implemented | `gateway/server/server.go:1489-1494` |
| `assignDungeon` calls `transfer.AssignDungeon` with the party id and the content id (`MapID`) | `gateway/server/server.go:1496-1503` |
| `AssignDungeon` rejects an empty party id, then calls `deps.Party.IsMember(ctx, deps.GameID, partyID, userID)`, then looks up the instance by party id | `gateway/transfer/dungeon.go:97-123` |
| `PartyMembership` interface | `gateway/transfer/party.go:39-43` |
| `NakamaParty.IsMember` posts `/v2/rpc/party_get?http_key=...` with a double-encoded `{party_id, game_id}` payload | `gateway/transfer/party.go:183-211` (endpoint `:200`) |
| An unknown party maps to `ErrPartyUnknown`; empty `PartyID` and no members also gives `ErrPartyUnknown` | `gateway/transfer/party.go:228-231` |
| Gateway reads `NAKAMA_HTTP_KEY`; without it dungeon entry stays disabled | `gateway/cmd/gateway/main.go:465-474` |
| Dungeon instance Redis keys keyed by party id | `shared/storage/redisstore/dungeon.go:15-16` |
| ADR-26: dungeon instance keyed by the party | `docs/ARCHITECTURE-DECISIONS.md:3554` |

Consequence for the ADR: `party_id` is already a free-form string checked server-side. A match id can ride in that field (prefix or lookup) with no `wire.proto` field and no `protocol_version` change. The prefix or lookup branch lives in `gateway/server/server.go:1294` and the membership check in `gateway/transfer/party.go:183`.

### 8.3 Existing Nakama plugin modules and party storage ids

| Fact | Cite |
|------|------|
| Plugin entry `InitModule(ctx, logger, db, nk, initializer)` | `nakama/main.go:32` |
| Packages under `backend/nakama`: `admin`, `auth`, `catalog`, `character`, `econ`, `economy`, `gamectx`, `internal`, `ledger`, `purchase`, `social` | directory listing of `backend/nakama` |
| `social` package files: `errors.go`, `party.go`, `ratelimit.go` (+ tests). There is no chat, friends, guild, matchmaker or moderation code | directory listing of `backend/nakama/social` |
| Auth hooks registered (gateway token RPC, after-authenticate device/email, before-authenticate for every provider, before-session-refresh) | `nakama/main.go:40-76` |
| Ledger storage guards `RegisterBeforeWriteStorageObjects` and `RegisterBeforeDeleteStorageObjects` | `nakama/main.go:125-128` |
| Party RPC registration loop: `party_create`, `party_join`, `party_leave`, `party_get` | `nakama/main.go:133-148`; names at `nakama/social/party.go:62-65` |
| Comment that `party_get` is called by the gateway over `runtime.http_key` | `nakama/main.go:133-135` |
| Party storage ids: collection `scoped(game, "party")` (const `PartyCollection = "party"`), key `<party id>`, owner SYSTEM | `nakama/social/party.go:21`, `:81` |
| Membership storage ids: collection `scoped(game, "party_member")` (const `MembershipCollection`), key `"current"` (const `MembershipKey`), owner the user | `nakama/social/party.go:22`, `:84`, `:89` |
| Default game keeps bare names; other games use `"<game>.<name>"` | `nakama/social/party.go:24`; `nakama/gamectx/gamectx.go:113-120` (`Scoped`) |
| Party record is system-owned with permissions 0/0 | `nakama/social/party.go:26-28` |
| `MaxPartyMembers = 4` | `nakama/social/party.go:74` |
| `newPartyID` returns a random 128-bit hex id | `nakama/social/party.go:148` |
| `party_get` handler | `nakama/social/party.go:635-649` (func at `:649`) |
| Party read helper uses `gamectx.Scoped(game, PartyCollection)` | `nakama/social/party.go:174`, `:182` |
| Game resolution helpers `GameFromVars`, `GameFromContext`, `Allowed`, `AllowList` | `nakama/gamectx/gamectx.go:57-102` |
| Per-user rate limit helper exists in `social` | `nakama/social/ratelimit.go` |
| Nakama server flag `--runtime.http_key` | `deploy/docker-compose.yml:343` |
| ADR-3 (gateway is a redirector, not a router) is the decision the socket amendment changes | `docs/ARCHITECTURE-DECISIONS.md:218` |
| ADR-33 (game id in tokens, registry and Nakama data) | `docs/ARCHITECTURE-DECISIONS.md:4355` |
| Newest numbered ADR in this worktree is ADR-35 | `docs/ARCHITECTURE-DECISIONS.md:5802`. Re-read `origin/develop` before integration; the run-lead note says ADR-36 is taken by `s9-extensibility`, so the social ADR is ADR-37. |

Important for the ADR: the repo's `party_id` is the storage party id (random hex, `social/party.go:143`). Nakama's own realtime party id (in `PartyMatchmakerAdd.party_id` and `MatchmakerEntry.GetPartyId()`) is a different identifier. The ticket rules must map one to the other, for example by the plugin writing the Nakama party id into the storage party record, or by refusing `PartyMatchmakerAdd` unless a storage party exists and the caller leads it.

## 9. Open verification items for the implementation task

These are the rows marked "server behaviour, not verifiable in nakama-common". Check each on a running Nakama 3.x before code depends on it.

1. `RegisterMatchmakerMatched` return value: empty string vs non-empty, and what clients receive in `MatchmakerMatched`.
2. Whether `ChannelMessageSend` (server-side) bypasses `RegisterBeforeRt("ChannelMessageSend")`.
3. Whether `UsersBanId` also disconnects live realtime sessions, and whether `disable_time` clears after `UsersUnbanId`.
4. Whether an `http_key` RPC call has a user id in `ctx`.
5. `StorageList` ordering for a time-ordered cursor.
6. The exact `RegisterBeforeRt` id strings for `PartyMatchmakerAdd` and `PartyMatchmakerRemove` at plugin start (an unknown id must fail loudly).
