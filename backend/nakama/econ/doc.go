// Package econ is the economy v1 contract of the Nakama plugin (ADR-34): RPC
// names, storage collection names, error values and refusal reasons, the
// request and response payloads of every economy RPC, the catalog document
// types, changesets and the stored records, plus the narrow NK interface the
// economy packages program against.
//
// It holds types, constants and small pure helpers only. The RPC logic lives
// in the packages that build on it:
//
//	catalog/   admin_catalog_publish, catalog_get, catalog validation and Load
//	ledger/    economy_apply, ledger.Apply, the storage before-hooks
//	admin/     admin_wallet_adjust, admin_deliver, delivery_list_pending,
//	           delivery_ack, admin_ledger_list, admin_purchase_list
//	purchase/  purchase_validate and the PurchaseValidator implementations
//	economy/   reward_kills v2 (and v1), reward_kill, submit_kill, get_leaderboard
//
// docs/API.md, part "Economy v1 (ADR-34)", is the normative description of
// everything declared here; the two must change together.
//
// Every collection name and every wallet currency key declared here is BARE.
// Callers scope it per game with gamectx.Scoped(game, name) before any storage
// or wallet access (ADR-33 D4); the default game keeps the bare names.
package econ
