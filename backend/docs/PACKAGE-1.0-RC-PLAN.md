# Package 1.0 release-candidate plan

**Status: Approved (owner blanket approval 2026-12-22, relayed by parent run lead).** Date: 2026-12-22.
The freeze lists, the tier assignments and the target dates below were written as proposals
and are approved by that blanket approval (gate `owner-approval`, see
[Human gates](#7-human-gates)). Where later sections still say "proposed", read it as approved by that
blanket approval. No ADR is edited by this
document; where it touches an ADR it reads it only.

## 1. Purpose and status

Five public surfaces are meant to reach 1.0 together with the public launch of the hosting
platform:

1. `com.cuvara.netcode` (Unity package, repo `Cuvara/Netcode`)
2. `com.cuvara.dots` (Unity package, repo `Cuvara/UnityDots`)
3. `com.cuvara.uitoolkit` (Unity package, repo `Cuvara/UIToolkit`)
4. the hosting-platform control-plane API contract (repo `Cuvara/hosting-platform`)
5. the Shared.GameLogic (SGL) engine contract (this repo)

For each surface this plan gives: the **freeze list** (what becomes the 1.0 SemVer promise),
what **stays internal or experimental**, the **known breaking changes** still planned before
1.0, the **RC exit criteria**, and a **target date**. Every entry names its source: the
repo and path at the planning-time ref, written as plain text because the other repos are
not linkable from here.

How to read the tiers used below:

| Tier | Meaning for 1.0 |
|------|-----------------|
| **Frozen** | Part of the 1.0 promise. A removal or signature change after 1.0 is a MAJOR bump. |
| **Provisional** | Public today and shipped, but not in the 1.0 promise: may change in a MINOR release. Must be named as such in the package's `SUPPORT-POLICY.md`. |
| **Internal** | Not public API. Already `internal`, or proposed to become `internal` **before the RC** (making a public type internal is itself a breaking change, so it can only happen in 0.x or in the RC). |

Out of scope for this plan: new features, the release procedure itself (tags, GitHub
Releases, `npm publish` in each package's `release.yml`), and prices.

## 2. Planning-time refs

All other repos were read **read-only** with `git -C <repo> show <ref>:<path>` and
`git -C <repo> ls-tree -r <ref>`. Nothing was checked out or written there.

| Surface | Repo and local path | Ref read | Commit | Notes |
|---------|---------------------|----------|--------|-------|
| `com.cuvara.netcode` 0.53.0 | `Cuvara/Netcode`, `C:/Workspaces/UnityIndie/Netcode` | tag `v0.53.0` | `07b50e3` (= `origin/develop`) | default branch `develop`; CHANGELOG 0.53.0 dated 2026-12-09 |
| `com.cuvara.dots` 0.35.0 | `Cuvara/UnityDots`, `C:/Workspaces/UnityIndie/UnityDots` | tag `v0.35.0` | `1807fae` (= `origin/main`) | CHANGELOG 0.35.0 dated 2026-12-01 |
| `com.cuvara.uitoolkit` 0.10.0 | `Cuvara/UIToolkit`, `C:/Workspaces/UnityIndie/UIToolkit` | tag `v0.10.0` | `687a36b` (= `origin/main`) | CHANGELOG 0.10.0 dated 2026-11-30 |
| SGL 0.10.0, engine contract 0.2 | this repo | tag `sgl-v0.10.0` (`eea53a7b`), contract file `tools/sgl-template/engine-contract-version` = `0.2` | worktree base `2daf9cc7` | `git diff sgl-v0.10.0 HEAD` over `backend/gameserver-dotnet/Shared.GameLogic`, `backend/gameserver-dotnet/Shared.GameLogic.Contract` and `tools/sgl-template` is empty, so the sources read equal the tag |
| Hosting contract 0.15.0 | `Cuvara/hosting-platform`, `C:/Workspaces/UnityIndie/hosting-platform` | local `HEAD` | `58ef0fe` | `package.json` name `hosting-platform-contract`, `api/openapi.yaml` `info.version: 0.15.0` |

Two facts about these refs that the owner should know before approving anything:

- **The hosting contract moved on.** The local fetched `origin/main` of `Cuvara/hosting-platform`
  is 64 commits ahead of `58ef0fe` and is at contract **0.19.0** (`package.json`; CHANGELOG
  entries for 0.16.0 to 0.19.0). Four operations exist there that the 0.15.0 freeze list does
  not have: `exportStack`, `listStackExports`, `getStackExport`, `getStackLogs` (compared by
  `operationId`: 37 at `58ef0fe`, 41 at `origin/main`). The hosting freeze list in section 3.4
  is written for 0.15.0 as the task asked, and **must be re-read at `origin/main` before it is
  approved**.
- **CI is green at the planning refs.** `gh run list` shows a successful `CI` run on each head
  commit: Netcode `develop` `07b50e3` (2026-12-09), UnityDots `main` `1807fae` (2026-12-01),
  UIToolkit `main` `687a36b` (2026-11-30). This is a planning-time reading, not an RC exit
  check; section 4 repeats it for the RC commit.

## 3. Per-surface freeze lists

### 3.1 `com.cuvara.netcode`

Unity 6000.6 minimum, `package.json` `license: MIT`, wire protocol `Current = 3`,
`MinimumServerVersion = 2` (`Runtime/Protocol/WireProtocolVersion.cs`). Assemblies
(asmdef files named in the first row below): `Cuvara.Netcode.Runtime` (references `UniTask`, `Shared.GameLogic`),
`Cuvara.Netcode.DI` and `Cuvara.Netcode.Bootstrap` (both gated by `CUVARA_NETCODE_VCONTAINER`,
which `versionDefines` sets when `jp.hadashikick.vcontainer` is installed).

**Frozen (proposed).** Source column is a path in repo `Cuvara/Netcode` at `v0.53.0`.

| Area | Namespace and key types or entry points | Source |
|------|------------------------------------------|--------|
| Assembly names | `Cuvara.Netcode.Runtime`, `Cuvara.Netcode.DI`, `Cuvara.Netcode.Bootstrap`. `com.cuvara.dots` references `Cuvara.Netcode.Runtime` by name, and the gate defines key on the package id `com.cuvara.netcode`. | `Runtime/Cuvara.Netcode.Runtime.asmdef`, `Runtime/DI/Cuvara.Netcode.DI.asmdef`, `Runtime/Bootstrap/Cuvara.Netcode.Bootstrap.asmdef`; UnityDots `Runtime.Netcode/Cuvara.DOTS.Netcode.asmdef` |
| Client facade | `Cuvara.Netcode.Client`: `NetworkClient` (`ConnectAsync`, `ConnectToDungeonAsync`, `TransferToMapAsync`, `SendCommandAsync`, `GetDiagnostics`, `DecorateTransports`, `Disconnect`, `Dispose`, `World`), `NetworkSettings`, `NetworkClientState`, `NetworkClientDiagnostics`, `ConnectionStateChangedEvent`, `IConnectionStateObserver`, `NetworkException`, `MapAssignment`, `ServerTimeInfo`, `GracefulDisconnectOptions`, `CommandChannelErrors` | `Runtime/Client/NetworkClient.cs`, `NetworkSettings.cs`, `NetworkClientState.cs`, `NetworkClientDiagnostics.cs`, `ConnectionStateChangedEvent.cs` (declares `IConnectionStateObserver` too), `NetworkException.cs`, `MapAssignment.cs`, `ServerTimeInfo.cs`, `GracefulDisconnectOptions.cs`, `CommandChannelErrors.cs` (all in `Runtime/Client/`) |
| Reconnect | `ReconnectPolicy`, `ReconnectionProgress`, `ReconnectDecision`, `ReconnectExhaustedException`. The decision table lives in the internal `FailureClassifier`; the table's behaviour is documented, the class is not API. | `Runtime/Client/ReconnectPolicy.cs` (declares `ReconnectDecision` and `ReconnectExhaustedException` too), `Runtime/Client/ReconnectionProgress.cs`; `Documentation~/NETCODE.md` "Reconnect policy" |
| Disconnect info | `Cuvara.Netcode.Connection`: `DisconnectCause`, `DisconnectInfo` (carried by the `NetworkClient` events `SessionClosed` and `GatewayClosed` and by `ReconnectPolicy.ForSessionClose`) | `Runtime/Connection/DisconnectCause.cs`, `Runtime/Connection/DisconnectInfo.cs` |
| Auth seam | `Cuvara.Netcode.Auth`: `IAuthProvider`, `DelegateAuthProvider`, `JoinTokenClaims` | `Runtime/Auth/IAuthProvider.cs`, `Runtime/Auth/DelegateAuthProvider.cs`, `Runtime/Auth/JoinTokenClaims.cs` |
| Wire protocol | `Cuvara.Netcode.Protocol`: `WireProtocolVersion`, `MsgType`, `KickReasons`, `IWireMessage`, `FacingCodec`; `Cuvara.Netcode.Protocol.Messages` (22 files, one per message; `GameEvent.cs` also declares `GameEventType` and `GameEventFlags`). Frozen **together with the wire contract**: the bytes are governed by `wire.proto` and the protocol version, not by package SemVer alone. | `Runtime/Protocol/WireProtocolVersion.cs`, `MsgType.cs`, `KickReasons.cs`, `IWireMessage.cs`, `FacingCodec.cs` (all in `Runtime/Protocol/`); `Runtime/Protocol/Messages/`: `AuthRequest.cs`, `AuthResponse.cs`, `CommandRequest.cs`, `CommandResult.cs`, `DisconnectMessage.cs`, `EnterWorldRequest.cs`, `EnterWorldResponse.cs`, `EntitySnapshot.cs`, `GameEvent.cs`, `InputMessage.cs`, `JoinTokenRequest.cs`, `JoinTokenResponse.cs`, `KickMessage.cs`, `PingMessage.cs`, `PongMessage.cs`, `ResyncRequest.cs`, `SealedClientHello.cs`, `SealedServerHello.cs`, `ServerPush.cs`, `SnapshotMessage.cs`, `StatusEffect.cs`, `StatValue.cs`; generated `Runtime/Protocol/Generated/Wire.cs` (namespace `RpgMmo.Wire.V1`) is regenerated from the server `wire.proto` and is not hand-edited |
| Codecs | `Cuvara.Netcode.Codec`: `IWireCodec`, `ProtobufWireCodec`, `JsonWireCodec`, `WireEncoding`, `WireFrame`, `WireCodecException` | `Runtime/Codec/IWireCodec.cs`, `ProtobufWireCodec.cs`, `JsonWireCodec.cs`, `WireEncoding.cs`, `WireFrame.cs`, `WireCodecException.cs` (all in `Runtime/Codec/`) |
| Transport seam | `Cuvara.Netcode.Transport`: `ITransport`, `ITransportFactory`, `ITransportDecorator`, `TransportDecorators`, `IFlushableTransport`, `DefaultTransportFactory`, `TransportKind`, `TransportKinds`, `NetworkEndpoint`, `TlsOptions`, `TlsPinMismatchException`, `TransportException`, and the public diagnostics of `KcpTransport` (`RtoMs`, `AwakeSilentMs`, `SilenceFailures`, `PendingSendSegments`, `DatagramsRejected`) | `Runtime/Transport/ITransport.cs`, `ITransportFactory.cs`, `ITransportDecorator.cs` (declares `TransportDecorators` too), `IFlushableTransport.cs`, `DefaultTransportFactory.cs`, `TransportKind.cs`, `TransportKinds.cs`, `NetworkEndpoint.cs`, `TlsOptions.cs`, `TransportException.cs` (declares `TlsPinMismatchException` too), `KcpTransport.cs` (diagnostic members only) (all in `Runtime/Transport/`); CHANGELOG 0.51.0 "A supported test-tool hook" |
| Snapshot and world | `Cuvara.Netcode.Snapshot`: `SnapshotResolver`, `ResolvedSnapshot`, `ResolvedEntity`, `ResolvedGameEvent`; `Cuvara.Netcode.World`: `WorldState` | `Runtime/Snapshot/SnapshotResolver.cs`, `Runtime/Snapshot/ResolvedSnapshot.cs`, `Runtime/Snapshot/ResolvedEntity.cs`, `Runtime/Snapshot/ResolvedGameEvent.cs`, `Runtime/World/WorldState.cs` |
| View layer | `Cuvara.Netcode.View`: `IEntityView`, `IEntityPoseView`, `IViewClock`, `WorldViewBinder`, `GameObjectEntityView`, `StopwatchViewClock`, `EntitySampleRing`. `com.cuvara.dots` implements `IEntityView` and `IEntityPoseView`. | `Runtime/View/IEntityView.cs`, `IEntityPoseView.cs`, `IViewClock.cs`, `WorldViewBinder.cs`, `GameObjectEntityView.cs`, `StopwatchViewClock.cs`, `EntitySampleRing.cs` (all in `Runtime/View/`); UnityDots `ROADMAP.md` "Netcode `IEntityView` adapter" |
| Interpolation | `Cuvara.Netcode.Interpolation`: `SnapshotInterpolation`, `InterpolationConfig`, `InterpolationClock`, `InterpolationSample`, `InterpolationRing`, `ISampleBuffer`. `com.cuvara.dots` calls `SnapshotInterpolation`. | `Runtime/Interpolation/SnapshotInterpolation.cs`, `InterpolationConfig.cs`, `InterpolationClock.cs`, `InterpolationSample.cs`, `InterpolationRing.cs`, `ISampleBuffer.cs` (all in `Runtime/Interpolation/`); UnityDots `ROADMAP.md` "Out of scope" |
| Prediction | `Cuvara.Netcode.Prediction`: `LocalMovePredictor`, `PredictionSettings`, `PredictionClockSteering`, `ProjectilePredictor`, `PredictedProjectile`, `InputCadence`, `InputSendSchedule`, `AckLatencyEstimator`, `SnapshotStalenessEstimator`, `TickRateEstimator` | `Runtime/Prediction/LocalMovePredictor.cs`, `PredictionSettings.cs`, `PredictionClockSteering.cs`, `ProjectilePredictor.cs` (declares `PredictedProjectile` too), `InputCadence.cs` (declares `InputSendSchedule` too), `AckLatencyEstimator.cs`, `SnapshotStalenessEstimator.cs`, `TickRateEstimator.cs` (all in `Runtime/Prediction/`); `Documentation~/PREDICTION.md` |
| Diagnostics | `Cuvara.Netcode.Diagnostics`: `INetLog`, `UnityNetLog`, `INetworkMetrics`, `NetworkMetrics`, `NetworkMetricsSnapshot`, `NetworkDiagnosticsViewModel` | `Runtime/Diagnostics/INetLog.cs`, `UnityNetLog.cs`, `INetworkMetrics.cs` (declares `NetworkMetricsSnapshot` too), `NetworkMetrics.cs`, `NetworkDiagnosticsViewModel.cs` (all in `Runtime/Diagnostics/`) |
| Content | `Cuvara.Netcode.Content`: `ContentClient`, `ContentReadyEvent`, `ContentSource`, `ContentException` | `Runtime/Content/ContentClient.cs` (declares `ContentSource` and `ContentException` too), `Runtime/Content/ContentReadyEvent.cs` |
| DI and bootstrap | `NetworkingRegistration` (`RegisterNetworking()`), `NetworkBootstrap`, `NetworkBootstrapConfig`. Frozen only while VContainer 1.18 is the optional gate. | `Runtime/DI/NetworkingRegistration.cs`, `Runtime/Bootstrap/NetworkBootstrap.cs`, `Runtime/Bootstrap/NetworkBootstrapConfig.cs` |

**Provisional (proposed): public today, not in the 1.0 promise.**

| Types | Why | Source |
|-------|-----|--------|
| `GatewayClient`, `GameSessionClient`, `SealedHandshakeClient`, `SealedRefusalReason`, `MonotonicClockDefault`, `WireConnection` | The two-hop plumbing that `NetworkClient` composes. Hosts are expected to call `NetworkClient`. | `Runtime/Client/GatewayClient.cs`, `Runtime/Client/GameSessionClient.cs`, `Runtime/Client/SealedHandshakeClient.cs`, `Runtime/Client/SealedRefusalReason.cs`, `Runtime/Client/MonotonicClockDefault.cs`, `Runtime/Connection/WireConnection.cs` |
| `DevAuthProvider`, `DevJwt` | Development tokens; not a production auth path. | `Runtime/Auth/DevAuthProvider.cs`, `Runtime/Auth/DevJwt.cs` |
| `PredictorTraceReplayer`, `PredictorTraceEvent`, `PredictorCall` | Diagnostic trace tooling for the predictor. | `Runtime/Prediction/PredictorTrace.cs` |
| `TcpTransport`, `KcpTransport` (except the diagnostics listed above), `Kcp`, `FrameBuffer`, `WireFraming`, `EntityHandleTable`, `EncodingSniffer` | Transport, framing and encoding-detection implementation details behind `ITransport` and `IWireCodec`. | `Runtime/Transport/TcpTransport.cs`, `Runtime/Transport/KcpTransport.cs`, `Runtime/Transport/Kcp.cs`, `Runtime/Transport/FrameBuffer.cs`, `Runtime/Transport/WireFraming.cs`, `Runtime/Snapshot/EntityHandleTable.cs`, `Runtime/Codec/EncodingSniffer.cs` |
| `ContentJsonReader` | Parser behind `ContentClient`. | `Runtime/Content/ContentJsonReader.cs` |

**Internal, or proposed to become internal before the RC.** Candidates that are `public` at
`v0.53.0` and are implementation detail: the whole `Cuvara.Netcode.Json` namespace
(`JsonBuilder`, `JsonParser`, `JsonValue`, `JsonKind`, `JsonParseException`; files
`Runtime/Json/JsonBuilder.cs`, `JsonParser.cs`, `JsonValue.cs`, `JsonKind.cs`, `JsonParseException.cs`), and the
`Cuvara.Netcode.Crypto` namespace (20 public types, among them `SealedSession`, `SealedHandshake`,
`SealedCrypto`, `SealedFrame`, `SealedExchange`, `SealedClientExchange`, `SealedKeyPair`,
`SealedAead`, `ISealedAead`, `SealedTranscriptSigner`, `ServerIdentityVerifier`,
`ISequenceValidator`, the sequence validators and result enums; files `Runtime/Crypto/SealedSession.cs`,
`SealedHandshake.cs`, `SealedCrypto.cs`, `SealedFrame.cs`, `SealedClientExchange.cs`,
`ServerIdentityVerifier.cs`, `SequenceValidator.cs`). Whether to make them `internal` is an
engineering decision that needs a usage check in `IndieRPGMMOAdventure` and `com.cuvara.dots`
first; the default if nobody objects is "Provisional".

Already `internal`: `FailureClassifier` and `FailureKind` (`Runtime/Client/FailureClassifier.cs`),
`CommandCorrelator` (`Runtime/Client/CommandCorrelator.cs`), `SglIdCheck` and `SglIdAgreement`
(`Runtime/Client/SglIdCheck.cs`), `SubscriberInvoker` (`Runtime/Diagnostics/SubscriberInvoker.cs`),
`KcpClientSession` (`Runtime/Transport/KcpClientSession.cs`), `KcpCrypto` and `Crc32`
(`Runtime/Transport/KcpCrypto.cs`), `UdpDatagramDrain` (`Runtime/Transport/UdpDatagramDrain.cs`).
`InternalsVisibleTo` goes to the two test assemblies only (`Runtime/AssemblyInfo.cs`:
`Cuvara.Netcode.Tests.Editor`, `Cuvara.Netcode.Tests.PlayMode`).

**Not part of the freeze:** all 18 `Samples~/*` (listed in `package.json` `samples`), the
vendored binaries `Runtime/Plugins/Google.Protobuf.dll` and `BouncyCastle.Cryptography.dll`
(third-party; the freeze covers the package API, not which Protobuf build it vendors), and
the generated `Wire.cs` internals beyond the message shapes.

**Known breaking changes still planned before 1.0:** none declared. Sources read:
`CHANGELOG.md` at `v0.53.0` (top entry is 0.53.0, there is no `[Unreleased]` section, 0.53.0
and 0.52.0 are additive or build-only; the last entry labelled breaking is 0.47.0, "gameplay is
KCP/UDP only", and 0.49.0 changed an absent snapshot speed to `NaN` without that label),
`README.md`, `Documentation~/NETCODE.md`, `Documentation~/WIRE-PROTOCOL.md`; the package has
no ROADMAP file. Items found that could still force a change, none of them scheduled:

- **JSON default encoding.** The README says JSON stays the registration default "so upgrades do
  not change behaviour" and `WireEncoding.Protobuf` is opt-in. ADR-9 (`ARCHITECTURE-DECISIONS.md`,
  read only) says the legacy JSON path "should be retired once no pre-Protobuf client remains". Flipping
  the default before 1.0 is a decision for the owner; after 1.0 it is a MAJOR change.
- **`map is not available`** is permanent for a reconnect but retried by the first-connect join
  loop (CHANGELOG 0.51.0, "NG-21"; "the fix is a separate change"). Behaviour, not API.
- **Single-candidate hold-tick rule** has a recorded known limitation (`Documentation~/NETCODE.md`,
  "Known limitation"). Behaviour, not API.
- **SGL pin metadata.** `package.json` `x-manualDependencies` still names `sgl-v0.7.0`, while the
  `sgl_id` feature in 0.53.0 needs `SglIdentity.Id` from `sgl-v0.9.0`+. Metadata fix, no API.

### 3.2 `com.cuvara.dots`

Unity 6000.6 minimum, Entities 6.6.0, Burst 2.0.0, Collections 6.6.0, Mathematics 1.4.0
(`package.json`). The package states its own stability rule: the **system group tree is the
ordering contract**, systems are `internal` ("a public system name is an accidental API promise",
`Runtime/AssemblyInfo.cs`). The freeze therefore lists groups, bootstraps, components and
interfaces, not systems. Three systems are `public` anyway at `v0.35.0` (`CameraFollowSystem`,
`PhysicsEventCollectorSystem`, `PhysicsMovementBridge`); they are Provisional, see "Internal" below.

Assemblies (eight asmdef files at `v0.35.0`, named in the first row below): `Cuvara.DOTS.Runtime` (core, no optional dependency),
`Cuvara.DOTS.Netcode` (gated `CUVARA_NETCODE`, `com.cuvara.netcode` >= 0.40.0),
`Cuvara.DOTS.Netcode.Prediction` (gated `CUVARA_NETCODE` >= 0.47.0 and `CUVARA_SHARED_GAMELOGIC`),
`Cuvara.DOTS.GameLogic` (gated `CUVARA_SHARED_GAMELOGIC`), `Cuvara.DOTS.DI` (gated VContainer),
`Cuvara.DOTS.GameFoundation` (gated UniT), `Cuvara.DOTS.Physics` (gated `com.unity.physics`),
`Cuvara.DOTS.Editor`.

**Frozen (proposed).** Source column is a path in repo `Cuvara/UnityDots` at `v0.35.0`.

| Area | Namespace and key types or entry points | Source |
|------|------------------------------------------|--------|
| Assembly names and gates | The eight assembly names above and the `defineConstraints` that decide whether each exists. A consumer must be able to install the core with only the four pinned Unity packages. | `Runtime/Cuvara.DOTS.Runtime.asmdef`, `Runtime.Netcode/Cuvara.DOTS.Netcode.asmdef`, `Runtime.Netcode.Prediction/Cuvara.DOTS.Netcode.Prediction.asmdef`, `Runtime.GameLogic/Cuvara.DOTS.GameLogic.asmdef`, `Runtime.DI/Cuvara.DOTS.DI.asmdef`, `Runtime.GameFoundation/Cuvara.DOTS.GameFoundation.asmdef`, `Runtime.Physics/Cuvara.DOTS.Physics.asmdef`, `Editor/Cuvara.DOTS.Editor.asmdef`; `ROADMAP.md` "Scope" (standalone-install rule) |
| System group tree | `Cuvara.DOTS.Groups`: `NetcodeSystemGroup`, `SnapshotApplyGroup`, `PredictionSystemGroup`, `ProvisioningSystemGroup`, `GameplaySystemGroup`, `MovementSystemGroup`, `LifecycleSystemGroup`, `ViewSystemGroup`, `ViewLifecycleGroup`, `ViewInterpolationGroup`, `ViewTransformSyncGroup`, `DotsEndSimulationCommandBufferSystem` | `Runtime/Groups/NetcodeSystemGroup.cs`, `SnapshotApplyGroup.cs`, `PredictionSystemGroup.cs`, `ProvisioningSystemGroup.cs`, `GameplaySystemGroup.cs`, `MovementSystemGroup.cs`, `LifecycleSystemGroup.cs`, `ViewSystemGroup.cs`, `ViewLifecycleGroup.cs`, `ViewInterpolationGroup.cs`, `ViewTransformSyncGroup.cs`, `DotsEndSimulationCommandBufferSystem.cs` (all in `Runtime/Groups/`); `ROADMAP.md` "Package-owned system group tree" |
| Install entry points | `DotsViewBootstrap` (`Install`, `IsInstalled`, `InstalledRegistry`, `InstallSystems`, `Uninstall`), `DotsSimulationBootstrap`, `DotsNetcodeBootstrap`, `DotsPredictionBootstrap`, `DotsModules`, `DotsModuleRecord`, `DotsModuleScope`, `SystemOrderVerifier`. The bootstraps of the optional camera, minimap, overlay and physics features are Provisional. | `Runtime/Views/DotsViewBootstrap.cs`, `Runtime/Simulation/DotsSimulationBootstrap.cs`, `Runtime.Netcode/DotsNetcodeBootstrap.cs`, `Runtime.Netcode.Prediction/DotsPredictionBootstrap.cs`, `Runtime/Modules/DotsModules.cs`, `Runtime/Modules/DotsModuleRecord.cs`, `Runtime/Modules/DotsModuleScope.cs`, `Runtime/Modules/SystemOrderVerifier.cs`; CHANGELOG 0.35.0 "Migration" |
| View seam | `IViewAssetProvider`, `IPooledViewLifecycle`, `IViewCascadeSink`, `NullViewCascadeSink`, `OutstandingLeasePolicy`, `ChunkViewProvisioner`, `ChunkState`, `ChunkReleaseResult`, `EntityViewRequest`, `EntityViewLink`, `EntityViewLinkCleanup`, `EntityViewRegistry`, `EntityViewRegistryReference`, `EntityViewCascade`, `ViewTransformOffset`, `ViewTransformSample` | `Runtime/Provisioning/IViewAssetProvider.cs`, `IPooledViewLifecycle.cs`, `IViewCascadeSink.cs`, `NullViewCascadeSink.cs`, `OutstandingLeasePolicy.cs`, `ChunkViewProvisioner.cs`, `ChunkState.cs`, `ChunkReleaseResult.cs` (all in `Runtime/Provisioning/`); `Runtime/Views/EntityViewRequest.cs`, `EntityViewLink.cs`, `EntityViewLinkCleanup.cs`, `EntityViewRegistry.cs`, `EntityViewRegistryReference.cs`, `EntityViewCascade.cs`, `ViewTransformSample.cs` (all in `Runtime/Views/`); `Runtime/Configuration/ViewTransformOffset.cs` |
| View configuration | `ViewConfig`, `ViewArchetypeLibrary`, `ViewConfigCatalog`, `ViewConfigRef`, `ViewConfigRecord`, `ViewConfigTable`, `ViewConfigTableReference`, `ViewConfigValidator`, `ViewConfigValidationReport`, `ViewConfigValidationException`, `ViewConfigIssue`, `ViewConfigIssueSeverity` | `Runtime/Configuration/ViewConfig.cs`, `ViewArchetypeLibrary.cs`, `ViewConfigCatalog.cs`, `ViewConfigRef.cs`, `ViewConfigRecord.cs`, `ViewConfigTable.cs`, `ViewConfigTableReference.cs`, `ViewConfigValidator.cs`, `ViewConfigValidationReport.cs` (declares the exception), `ViewConfigIssue.cs` (declares the severity enum) (all in `Runtime/Configuration/`); `Documentation~/CONFIG-VALIDATION.md` |
| Managed-state interop | `ManagedReferenceHolder`, `DotsManagedReferences`, and the core `*Reference` singleton structs introduced by the 0.35.0 migration: `DotsModuleRecordReference`, `EntityViewRegistryReference`, `ViewConfigTableReference`. The camera, minimap, overlay and physics `*Reference` structs are Provisional. | `Runtime/Interop/ManagedReferenceHolder.cs`, `Runtime/Interop/DotsManagedReferences.cs`, `Runtime/Modules/DotsModuleRecordReference.cs`, `Runtime/Views/EntityViewRegistryReference.cs`, `Runtime/Configuration/ViewConfigTableReference.cs`; CHANGELOG 0.35.0 "Migration" |
| Messaging | `IDotsPublisher<>`, `IDotsSubscriber<>`, `NullDotsPublisher<>`, `ViewSpawned`, `ViewDespawned`, `ChunkWarmed`, `ChunkReleased`, `ChunkCascadeReleased` | `Runtime/Messaging/IDotsPublisher.cs`, `IDotsSubscriber.cs`, `NullDotsPublisher.cs`, `ViewSpawned.cs`, `ViewDespawned.cs`, `ChunkWarmed.cs`, `ChunkReleased.cs`, `ChunkCascadeReleased.cs` (all in `Runtime/Messaging/`) |
| Simulation seam | `ISimulationModel`, `PassiveSimulationModel`, `SimMoveResult`, components `Health`, `TimeToLive`, `MoveToward`, `MoveData`, `SpinSpeed`, `SimConstants`, `SimEntity`, `SimBounds` | `Runtime/Simulation/ISimulationModel.cs`, `PassiveSimulationModel.cs`, `SimMoveResult.cs`, `Health.cs`, `TimeToLive.cs`, `MoveToward.cs`, `MoveData.cs`, `SpinSpeed.cs`, `SimConstants.cs`, `SimEntity.cs`, `SimBounds.cs` (all in `Runtime/Simulation/`) |
| Netcode adapter | `Cuvara.DOTS.Netcode`: `DotsEntityView`, `INetworkArchetypeResolver`, `TypeArchetypeResolver`, `SnapshotSpaceMapping`, `NetworkEntity`, `NetworkEntityState`, `NetworkEntityDescriptor`, `LocalNetworkEntity`, `ReconciliationAnchor`, `PredictedTransform`, `SnapshotSample`, `InterpolationSettings`, `EntityPose`, `IEntityAnimationReceiver`, `NetworkGameEvent`, `NetworkEntitySpawned`, `NetworkEntityDespawned`, `NetworkDespawnReason`, `NetworkEntityLifecycle` | `Runtime.Netcode/DotsEntityView.cs`, `INetworkArchetypeResolver.cs`, `TypeArchetypeResolver.cs`, `SnapshotSpaceMapping.cs`, `NetworkEntity.cs`, `NetworkEntityState.cs`, `NetworkEntityDescriptor.cs`, `LocalNetworkEntity.cs`, `ReconciliationAnchor.cs`, `PredictedTransform.cs`, `SnapshotSample.cs`, `InterpolationSettings.cs`, `EntityPose.cs`, `IEntityAnimationReceiver.cs`, `NetworkGameEvent.cs`, `EntityLifecycleEvents.cs` (declares `NetworkEntitySpawned`, `NetworkEntityDespawned`, `NetworkDespawnReason`), `NetworkEntityLifecycle.cs` (all in `Runtime.Netcode/`) |
| Prediction driver | `Cuvara.DOTS.Netcode.Prediction`: `DotsPredictionBootstrap`, `LocalPredictionReference` (read-only `Predictor`, `World`, `Steering`) | `Runtime.Netcode.Prediction/DotsPredictionBootstrap.cs`, `Runtime.Netcode.Prediction/LocalPredictionReference.cs` |

**Provisional (proposed).** These are public and shipped but the package's own docs mark them as
not exercised in the client, compile-checked only, or still being reworked:

| Types | Why | Source |
|-------|-----|--------|
| `Cuvara.DOTS.GameFoundation` (`GameFoundationViewAssetProvider`, `GameFoundationViewProvisioningVContainer`) | "implemented, compile-checked only", "not used by the client"; ROADMAP item D12 may change the provider choice | `Runtime.GameFoundation/GameFoundationViewAssetProvider.cs`, `Runtime.GameFoundation/GameFoundationViewProvisioningVContainer.cs`; `Documentation~/SUPPORT-MATRIX.md` §2; `ROADMAP.md` Done and "Planned, in order" 4 |
| `Cuvara.DOTS.DI` (`DotsViewsVContainer`, `DotsViewsLifetime`, `MessagePipeVContainer`, `NetworkLifecycleVContainer`, `SimulationModelVContainer`) | "no tests and no CI row; compile-checked by the client project only" | `Runtime.DI/DotsViewsVContainer.cs` (declares `DotsViewsLifetime` too), `Runtime.DI/MessagePipeVContainer.cs`, `Runtime.DI/NetworkLifecycleVContainer.cs`, `Runtime.DI/SimulationModelVContainer.cs`; `ROADMAP.md` "Known debts" |
| `Cuvara.DOTS.Physics` assembly: `PhysicsBodyFactory`, `PhysicsBodyValidation`, `ColliderLibrary`, `ColliderShape`, `SpatialQuery`, `PhysicsMovementBootstrap`, **`PhysicsMovementBridge` (public system)**, `PhysicsEventsBootstrap`, **`PhysicsEventCollectorSystem` (public system)**, `PhysicsContactTracker`, `PhysicsContactPhase`, `PhysicsPairKey`, `PhysicsEventBuffer`, `PhysicsEventBufferReference`, `EntityCollision`, `EntityTriggerEvent`; and `PhysicsDrivenMovement` in the core assembly | Optional assembly, no client call site; the two public systems are also proposed to become `internal` (see "Internal") | `Runtime.Physics/PhysicsBodyFactory.cs`, `PhysicsBodyValidation.cs`, `ColliderLibrary.cs`, `ColliderShape.cs`, `SpatialQuery.cs`, `PhysicsMovementBootstrap.cs`, `PhysicsMovementBridge.cs`, `PhysicsEventsBootstrap.cs`, `PhysicsEventCollectorSystem.cs`, `PhysicsContactTracker.cs`, `PhysicsContactPhase.cs`, `PhysicsPairKey.cs`, `PhysicsEventBuffer.cs`, `PhysicsEventBufferReference.cs`, `EntityCollision.cs`, `EntityTriggerEvent.cs` (all in `Runtime.Physics/`); `Runtime/Simulation/PhysicsDrivenMovement.cs`; `Documentation~/SUPPORT-MATRIX.md` §2; `Documentation~/PHYSICS.md` |
| Camera follow: `CameraFollowBootstrap`, `CameraFollowConfig` (with `CameraFollowMultiTargetPolicy`, `CameraFollowSwitchPolicy`, `CameraFollowTarget`), `CameraFollowConfigReference`, `CameraFollowMath`, **`CameraFollowSystem` (public system)** | Implemented and tested but "not in client"; the public system is proposed to become `internal` | `Runtime/Views/CameraFollowBootstrap.cs`, `CameraFollowConfig.cs`, `CameraFollowConfigReference.cs`, `CameraFollowMath.cs`, `CameraFollowSystem.cs` (all in `Runtime/Views/`); `Documentation~/SUPPORT-MATRIX.md` §2; `Documentation~/CAMERA-FOLLOW.md` |
| Minimap: `MinimapBootstrap`, `MinimapBuffer`, `MinimapBufferReference`, `MinimapEntry`, `MinimapMarker`, `MinimapPlane`, `IMinimapCategoryResolver`, `TypeMinimapCategoryResolver` | Implemented and tested but "not in client" | `Runtime/Views/MinimapBootstrap.cs`, `MinimapBuffer.cs`, `MinimapBufferReference.cs`, `MinimapEntry.cs`, `MinimapMarker.cs`, `MinimapPlane.cs` (all in `Runtime/Views/`); `Runtime.Netcode/IMinimapCategoryResolver.cs`, `Runtime.Netcode/TypeMinimapCategoryResolver.cs`; `Documentation~/SUPPORT-MATRIX.md` §2; `Documentation~/MINIMAP-OVERLAY.md` |
| View overlay: `ViewOverlayAnchor`, `ViewOverlayBuffer`, `ViewOverlayBufferReference`, `ViewOverlayData`, `ViewOverlayProjection` (with `ViewOverlayVisibility`, `ViewOverlayPlacement`), `ViewOverlayReconciler` (with `IViewOverlayPresenter`); `DotsViewBootstrap.GetOverlayBuffer` | Implemented and tested but "not in client" | `Runtime/Views/ViewOverlayAnchor.cs`, `ViewOverlayBuffer.cs`, `ViewOverlayBufferReference.cs`, `ViewOverlayData.cs`, `ViewOverlayProjection.cs`, `ViewOverlayReconciler.cs` (all in `Runtime/Views/`); `Runtime/Views/DotsViewBootstrap.cs`; `Documentation~/SUPPORT-MATRIX.md` §2; `Documentation~/MINIMAP-OVERLAY.md` |
| `PooledViewAssetProvider`, `ArchetypeFactory`, `EntityArchetypePreset` | Implemented and tested but "not in client" | `Runtime/Provisioning/PooledViewAssetProvider.cs`, `Runtime/Configuration/ArchetypeFactory.cs`, `Runtime/Configuration/EntityArchetypePreset.cs`; `Documentation~/SUPPORT-MATRIX.md` §2 |
| `ViewSortingKey` | "data-contract-only, formally unsupported until a 2D consumer exists" | `Runtime/Configuration/ViewSortingKey.cs`; `Documentation~/SUPPORT-MATRIX.md` §2 |
| `SharedGameLogicSimulation` (assembly `Cuvara.DOTS.GameLogic`) | Tracks `Shared.GameLogic` members that are outside the engine baseline (section 3.5, "Gap in the freeze"); freeze it only after that decision | `Runtime.GameLogic/SharedGameLogicSimulation.cs` |
| Adapter state components: `InterpolationState`, `InterpolationTimeline`, `EntityPoseView`, `NetworkEntityViewReference`, `NetworkIngestionMetrics`, `PendingNetworkGameEvent` | Public data written and read by the internal ingestion and interpolation systems; hosts talk to `DotsEntityView`. Proposal: confirm no client use, then Provisional or `internal` | `Runtime.Netcode/InterpolationState.cs`, `InterpolationTimeline.cs`, `EntityPose.cs` (declares `EntityPoseView` too), `NetworkEntityViewReference.cs`, `NetworkIngestionMetrics.cs`, `PendingNetworkGameEvent.cs` (all in `Runtime.Netcode/`) |
| `Cuvara.DOTS.Editor` (`EntityViewDebugWindow`) | "implemented, untested" | `Editor/EntityViewDebugWindow.cs`; `Documentation~/SUPPORT-MATRIX.md` §2 |

**Internal.** The package's own rule is that systems are `internal` (`Runtime/AssemblyInfo.cs`
comment). At `v0.35.0` that holds for these, all `[DisableAutoCreation]` and created explicitly by
the bootstraps: `HealthDeathSystem` (`Runtime/Simulation/HealthDeathSystem.cs`), `MoveBounceSystem`
(`Runtime/Simulation/MoveBounceSystem.cs`), `MoveTowardSystem` (`Runtime/Simulation/MoveTowardSystem.cs`),
`SpinSystem` (`Runtime/Simulation/SpinSystem.cs`), `TimeToLiveSystem` (`Runtime/Simulation/TimeToLiveSystem.cs`),
`EntityViewSpawnSystem` (`Runtime/Views/EntityViewSpawnSystem.cs`), `EntityViewDespawnSystem`
(`Runtime/Views/EntityViewDespawnSystem.cs`), `EntityViewTransformSyncSystem`
(`Runtime/Views/EntityViewTransformSyncSystem.cs`), `MinimapDataSystem` (`Runtime/Views/MinimapDataSystem.cs`),
`ViewOverlaySystem` (`Runtime/Views/ViewOverlaySystem.cs`), `ManagedReferenceTrackingSystem`
(`Runtime/Interop/ManagedReferenceTrackingSystem.cs`), `EntityPoseViewSystem`
(`Runtime.Netcode/EntityPoseViewSystem.cs`), `InterpolationClockSystem`
(`Runtime.Netcode/InterpolationClockSystem.cs`), `RemoteInterpolationSystem`
(`Runtime.Netcode/RemoteInterpolationSystem.cs`), `NetworkViewCommandSystem` and `NetworkViewCommand`
(`Runtime.Netcode/NetworkViewCommandSystem.cs`, `Runtime.Netcode/NetworkViewCommand.cs`), and
`LocalPredictionSystem` with `LocalPredictionState` (`Runtime.Netcode.Prediction/LocalPredictionSystem.cs`,
`Runtime.Netcode.Prediction/LocalPredictionState.cs`). Other `internal` helpers: `ParallelScheduling`
(`Runtime/Simulation/ParallelScheduling.cs`), `SimConversions` (`Runtime.GameLogic/SimConversions.cs`),
`MessagePipeDotsPublisher` and `MessagePipeDotsSubscriber` (`Runtime.DI/MessagePipeDotsPublisher.cs`,
`Runtime.DI/MessagePipeDotsSubscriber.cs`), `PackageMarkerEditor` (`Editor/PackageMarkerEditor.cs`).

**Exception to the rule: three public systems.** `CameraFollowSystem` (`Runtime/Views/CameraFollowSystem.cs`,
`public partial class : SystemBase`), `PhysicsEventCollectorSystem`
(`Runtime.Physics/PhysicsEventCollectorSystem.cs`, `public partial class : SystemBase`) and
`PhysicsMovementBridge` (`Runtime.Physics/PhysicsMovementBridge.cs`, `public partial struct : ISystem`) are
`public` at `v0.35.0`, although each is `[DisableAutoCreation]` and created by its bootstrap. They belong to
optional features and are listed in the Provisional tier above, not in the freeze. Proposal: make all three
`internal` before the RC, as the package's own comment demands; making them `internal` is itself breaking,
so it has to happen in 0.x or the RC. If the owner prefers to keep them public, they stay Provisional.

`InternalsVisibleTo` goes to four `Cuvara.DOTS.Tests.*` assemblies only (`Runtime`, `Editor`, `Netcode`,
`Prediction`) (`Runtime/AssemblyInfo.cs`, `Runtime.Netcode/AssemblyInfo.cs`,
`Runtime.Netcode.Prediction/AssemblyInfo.cs`). Not in the freeze: `Samples~/*` (5 samples,
including two copies of `PrimitiveViewAssetProvider`; a third lives in the client).

**Known breaking changes still planned before 1.0:** none declared. Sources read: `CHANGELOG.md`
(`[Unreleased]` is empty at `v0.35.0`; the last breaking change, 0.35.0, already shipped with a
`### Migration` section), `ROADMAP.md` ("In progress", "Planned, in order", "Known debts"),
`Documentation~/SUPPORT-MATRIX.md`, `Documentation~/RELEASE.md`. Roadmap items that could change
public behaviour, none scheduled and none labelled breaking:

- **D10, ingestion and transform ownership** (per-session ownership, one interpolation path per
  entity): may change adapter behaviour that hosts see.
- **D12, production view-provider choice** (GameFoundation pool versus the package pool): may demote
  `Cuvara.DOTS.GameFoundation` or `PooledViewAssetProvider`.
- **Netcode floors.** The `versionDefines` accept `com.cuvara.netcode` >= 0.40.0 (adapter) and
  >= 0.47.0 (prediction) while the current line is 0.53.0. Raising a floor to a 1.0 netcode is a
  decision, not a given.
- **Documentation conflict to fix before the RC.** `ROADMAP.md` still says there is "no
  collision/trigger collector" and `EntityCollision`/`EntityTriggerEvent` are data-contract-only,
  while `Documentation~/SUPPORT-MATRIX.md` lists `PhysicsEventCollectorSystem`, `PhysicsContactTracker`
  and `PhysicsEventsBootstrap` as implemented with tests. Both files are in the same tag, and the
  SUPPORT-MATRIX header still reads "0.27.1 + `feat/matrix-events`". The freeze list above follows
  the source tree, not either document.

### 3.3 `com.cuvara.uitoolkit`

Unity 6000.6 minimum. Declared dependencies (`package.json`): UniTask 2.5.11, `com.unity.modules.uielements`,
VContainer 1.18.0. `x-nonDependencies` records two deliberate absences: `com.gdk.core`
(GameFoundation must depend on this package, never the reverse) and `com.frostbun.*` (asset loading
goes through `IVisualTreeAssetLoader`, which the host implements).

Assemblies (asmdef files named in the first row below, plus `Runtime/TestSupport/Cuvara.UIToolkit.TestSupport.asmdef` and `Editor/Figma/Cuvara.UIToolkit.Editor.Figma.asmdef`): `Cuvara.UIToolkit` (core, references `UniTask`),
`Cuvara.UIToolkit.VContainer`, `Cuvara.UIToolkit.Ecs` (gated `CUVARA_UITOOLKIT_ENTITIES`),
`Cuvara.UIToolkit.Motion`, `Cuvara.UIToolkit.Prototype` (both standalone, no references),
`Cuvara.UIToolkit.TestSupport`, `Cuvara.UIToolkit.Editor`, `Cuvara.UIToolkit.Editor.Figma`
(gated `CUVARA_UITOOLKIT_FIGMA`, needs `com.unity.ui.figma` 0.3.0-exp.1 or later).

**Frozen (proposed).** Source column is a path in repo `Cuvara/UIToolkit` at `v0.10.0`.

| Area | Namespace and key types or entry points | Source |
|------|------------------------------------------|--------|
| Assembly names and gates | `Cuvara.UIToolkit`, `.VContainer`, `.Ecs`, `.Motion`, `.Prototype`, `.Editor` (names and gates as above) | `Runtime/Cuvara.UIToolkit.asmdef`, `Runtime/VContainer/Cuvara.UIToolkit.VContainer.asmdef`, `Runtime/Ecs/Cuvara.UIToolkit.Ecs.asmdef`, `Runtime/Motion/Cuvara.UIToolkit.Motion.asmdef`, `Runtime/Prototype/Cuvara.UIToolkit.Prototype.asmdef`, `Editor/Cuvara.UIToolkit.Editor.asmdef` |
| View contracts | `Cuvara.UIToolkit.Core`: `IUIToolkitView`, `IViewLayer`, `IViewSurface`, `IVisualTreeAssetLoader`, `IPresenterInstantiator`; `Cuvara.UIToolkit.View`: `BaseUIToolkitView`, `UIToolkitViewFactory`, `VisualElementViewLayer`, `VisualElementViewSurface`; `Cuvara.UIToolkit.ViewModel`: `BindableViewModel` | `Runtime/Core/IUIToolkitView.cs`, `Runtime/Core/IViewLayer.cs` (declares `IViewSurface` too), `Runtime/Core/IVisualTreeAssetLoader.cs` (declares `IPresenterInstantiator` too), `Runtime/View/BaseUIToolkitView.cs`, `Runtime/View/UIToolkitViewFactory.cs`, `Runtime/View/VisualElementViewLayer.cs` (declares `VisualElementViewSurface` too), `Runtime/ViewModel/BindableViewModel.cs` |
| Screen flow | `Cuvara.UIToolkit.Flow`: `IScreenNavigator`, `ScreenNavigator`, `ScreenOptions`, `ScreenRegistry`, `ScreenRegistration`, `ScreenLifecycleState`, `IScreenScope`, `IScreenScopeFactory`, `IUIToolkitScreenPresenter`, `BaseUIToolkitScreenPresenter`, `BaseUIToolkitPopupPresenter`, `ScreenSubscriptions`, `RootBackPolicy`, `ConfirmDialog`, `ToastService`, `ToastType`, `SettingsModel`, `LoadingProgressTracker`; `Flow.Transitions`: `IScreenTransition`, `FadeTransition`, `SlideTransition` | `Runtime/Flow/IScreenNavigator.cs` (declares `RootBackPolicy` too), `Runtime/Flow/ScreenNavigator.cs`, `Runtime/Flow/ScreenOptions.cs`, `Runtime/Flow/ScreenRegistry.cs` (declares `ScreenRegistration` too), `Runtime/Flow/ScreenLifecycleState.cs`, `Runtime/Flow/IScreenScopeFactory.cs` (declares `IScreenScope` too), `Runtime/Flow/IUIToolkitScreenPresenter.cs`, `Runtime/Flow/BaseUIToolkitScreenPresenter.cs` (declares `BaseUIToolkitPopupPresenter` too), `Runtime/Flow/ScreenSubscriptions.cs`, `Runtime/Flow/ConfirmDialog.cs`, `Runtime/Flow/ToastService.cs` (declares `ToastType` too), `Runtime/Flow/SettingsModel.cs`, `Runtime/Flow/LoadingProgressTracker.cs`, `Runtime/Flow/Transitions/IScreenTransition.cs`, `Runtime/Flow/Transitions/FadeTransition.cs`, `Runtime/Flow/Transitions/SlideTransition.cs` |
| Collections | `Cuvara.UIToolkit.Collections`: `UIToolkitListAdapter`, `UIToolkitGridAdapter`, `UIToolkitMultiTemplateListAdapter`, `MultiTemplateModel`, `IUIToolkitItemView`, `IUIToolkitItemPresenter<>`, `BaseUIToolkitItemPresenter<>`, `BaseUIToolkitItemView`, `UIToolkitItemViewFactory`, `ActivatorPresenterInstantiator` | `Runtime/Collections/UIToolkitListAdapter.cs`, `Runtime/Collections/UIToolkitGridAdapter.cs`, `Runtime/Collections/UIToolkitMultiTemplateListAdapter.cs` (declares `MultiTemplateModel` too), `Runtime/Collections/IUIToolkitItemView.cs` (declares `BaseUIToolkitItemView` too), `Runtime/Collections/BaseUIToolkitItemPresenter.cs` (declares `IUIToolkitItemPresenter<>` too), `Runtime/Collections/UIToolkitItemViewFactory.cs`, `Runtime/Collections/ActivatorPresenterInstantiator.cs` |
| Host plumbing | `Cuvara.UIToolkit.Managers`: `RootUIDocument`, `ViewLayers`; `Cuvara.UIToolkit.Input`: `BackNavigationSource`; `Cuvara.UIToolkit.Utilities`: `SafeAreaCalculator`, `SafeAreaApplyMode`, `SafeAreaElement`, `PanelScaleRatio`, `UIToolkitPanelScaleRatio`, `VisualElementQueryExtensions` | `Runtime/Managers/RootUIDocument.cs` (declares `ViewLayers` too), `Runtime/Input/BackNavigationSource.cs`, `Runtime/Utilities/SafeAreaCalculator.cs`, `Runtime/Utilities/SafeAreaElement.cs` (declares `SafeAreaApplyMode` too), `Runtime/Utilities/PanelScaleRatio.cs` (declares `UIToolkitPanelScaleRatio` too), `Runtime/Utilities/VisualElementQueryExtensions.cs` |
| Theme contract | `Cuvara.UIToolkit.Theme`: `CuvaraTheme`, `ICuvaraThemeService`, `CuvaraThemeService`, and the 20 semantic `--cuvara-*` USS custom properties of `CuvaraTheme.uss` (names and meaning) | `Runtime/Theme/CuvaraTheme.cs`, `Runtime/Theme/ICuvaraThemeService.cs`, `Runtime/Theme/CuvaraThemeService.cs`, `Runtime/Theme/Resources/CuvaraTheme.uss`; CHANGELOG 0.8.0 "Theme contract"; `Documentation~/THEMING.md` |
| VContainer registration | `UIToolkitRegistration` (`RegisterUIToolkit()`), `ScreenFlowRegistration` (`RegisterScreenFlow`, `RegisterScreen<TPresenter, TView>`, `RegisterPopup<TPresenter, TView>`), `VContainerScreenScopeFactory` | `Runtime/VContainer/UIToolkitRegistration.cs`, `Runtime/VContainer/ScreenFlowRegistration.cs` (declares `VContainerScreenScopeFactory` too) |
| ECS presentation adapter | `Cuvara.UIToolkit.Ecs`: `IViewModelSink`, `EcsViewModelBridge`, `EcsAutoSinkBinder`, `EcsSinkRegistration`; contract: ECS never touches the visual tree | `Runtime/Ecs/IViewModelSink.cs`, `Runtime/Ecs/EcsViewModelBridge.cs`, `Runtime/Ecs/EcsAutoSinkBinder.cs`, `Runtime/Ecs/EcsSinkRegistration.cs`; `Documentation~/HYBRID-DATA-BINDING.md` |
| Editor, stable by contract | The ScreenCreator menu and its generated output, the UXML codegen (`Cuvara.UIToolkit.Codegen`), the import validator rule codes `FIG001`-`FIG051` and the `validate` verb of `Tools~/UxmlCodegenCli` (exit codes 0, 1, 2; `--json` keys) | `Editor/ScreenCreator/ScreenCreatorWizard.cs`, `Editor/Codegen/UxmlBindingMenuItems.cs` (internal; the menu entry), `Editor/FigmaCore/FigmaDiagnostic.cs` (rule codes), `Editor/FigmaCore/FigmaImportValidator.cs`, `Tools~/UxmlCodegenCli/Program.cs`, `Tools~/UxmlCodegenCli/FigmaValidateCommand.cs`; CHANGELOG 0.8.0 "Figma import validator"; `Documentation~/UXML-CODEGEN.md`; `Documentation~/RELEASE-TEST-MATRIX.md` (CLI row) |

**Provisional (proposed).**

| Types | Why | Source |
|-------|-----|--------|
| `Cuvara.UIToolkit.Editor.Figma` assembly (`FigmaDiagnosticsWindow`, `FigmaImportResultStore`, `FigmaMappingPreset`, `FigmaMappingPresetCommand`, `FigmaPaths`, `FigmaProfile`, `FigmaProfileValidator`, `FigmaTokenBridge`) | The Unity connector `com.unity.ui.figma` is experimental ("`0.x` releases may change the manifest or the mapping asset"; "treat its API as unstable"). | `Editor/Figma/Cuvara.UIToolkit.Editor.Figma.asmdef`, `Editor/Figma/FigmaDiagnosticsWindow.cs`, `Editor/Figma/FigmaImportResultStore.cs`, `Editor/Figma/FigmaMappingPreset.cs`, `Editor/Figma/FigmaMappingPresetCommand.cs`, `Editor/Figma/FigmaPaths.cs`, `Editor/Figma/FigmaProfile.cs`, `Editor/Figma/FigmaProfileValidator.cs`, `Editor/Figma/FigmaTokenBridge.cs`; `Documentation~/FIGMA-INTEGRATION.md` "Experimental connector"; `Documentation~/MIGRATION-0.8.md` |
| `Cuvara.UIToolkit.Prototype` (`PrototypeRunner`, `UiInputSimulator`, `UiClicks`, `ScreenTransitionSignal`, `MotionSheets`, `PrototypeFlowFile` and the other `Prototype*` flow types) and its `flow.json` v1 contract | New in 0.9.0. The file format has its own rule ("`version` is the major; the runner rejects any other value; changes within a major are additive only") and is stable on that rule, but the C# runner is new. | `Runtime/Prototype/Cuvara.UIToolkit.Prototype.asmdef`, `Runtime/Prototype/PrototypeRunner.cs`, `Runtime/Prototype/PrototypeFlow.cs`, `Runtime/Prototype/PrototypeTransition.cs`, `Runtime/Prototype/ScreenTransitionSignal.cs`, `Runtime/Prototype/UiClicks.cs`, `Runtime/Prototype/UiInputSimulator.cs`; CHANGELOG 0.9.0; `Documentation~/PROTOTYPE-FLOW.md`, `Documentation~/prototype-flow.schema.json` |
| `Cuvara.UIToolkit.Motion` (`UiMotion`, `MotionHandle`, `MotionPresets`, `MotionClip`, `MotionEasing`, `MotionTypes` contents, `VisualElementTarget`, `MotionExamples`) | New in 0.9.0, copied from penpot-uitoolkit-bridge | `Runtime/Motion/Cuvara.UIToolkit.Motion.asmdef`, `Runtime/Motion/UiMotion.cs`, `Runtime/Motion/MotionHandle.cs`, `Runtime/Motion/MotionPresets.cs`, `Runtime/Motion/MotionClip.cs`, `Runtime/Motion/MotionEasing.cs`, `Runtime/Motion/MotionTypes.cs`, `Runtime/Motion/VisualElementTarget.cs`, `Runtime/Motion/MotionExamples.cs`; CHANGELOG 0.9.0; `Documentation~/MOTION.md` |
| `Editor/SlicedArt` (`SlicedArtImporter`, `SlicedArtSettings`, `SliceSidecar`) and `Editor/ImportCheck` (`UiImportChecker`, `UiImportCheckResult`) | New in 0.9.0; the sliced-art importer is off by default | `Editor/SlicedArt/SlicedArtImporter.cs`, `Editor/SlicedArt/SlicedArtSettings.cs`, `Editor/SlicedArt/SliceSidecar.cs`, `Editor/ImportCheck/UiImportChecker.cs`; CHANGELOG 0.9.0; `Documentation~/SLICED-ART.md` |
| `Cuvara.UIToolkit.TestSupport` (`FakeBackSource`, `FakeScopeFactory`, `FakeViewLayer`, `RecordingViewSurface`, `FakeVisualTreeAssetLoader`, `ScreenLifecycleRecorder`, `ScreenSubscriptionsAssertions`, `SpyViewModelSink`) | Test doubles shipped in `Runtime/` | `Runtime/TestSupport/Cuvara.UIToolkit.TestSupport.asmdef`, `Runtime/TestSupport/FakeBackSource.cs`, `FakeScopeFactory.cs`, `FakeViewLayer.cs`, `FakeVisualTreeAssetLoader.cs`, `ScreenLifecycleRecorder.cs`, `ScreenSubscriptionsAssertions.cs`, `SpyViewModelSink.cs` (all in `Runtime/TestSupport/`) |
| `Cuvara.UIToolkit.Editor` codegen and wizard internals (`UxmlBindingGenerator`, `UxmlBindingPipeline`, `UxmlCodegenException`, `UxmlIdentifier`, `UxmlNamespaceResolver`, `ScreenCreatorPlan`, `ScreenCreatorTemplates`, `ScreenCreatorWizard`) | Public C# types behind the stable editor entry points of the freeze table; the contract is the menu command, the generated output and the CLI, not these classes. | `Editor/Codegen/Core/UxmlBindingGenerator.cs`, `Editor/Codegen/Core/UxmlBindingPipeline.cs`, `Editor/Codegen/Core/UxmlCodegenException.cs`, `Editor/Codegen/Core/UxmlIdentifier.cs`, `Editor/Codegen/Core/UxmlNamespaceResolver.cs`, `Editor/ScreenCreator/ScreenCreatorPlan.cs`, `Editor/ScreenCreator/ScreenCreatorTemplates.cs`, `Editor/ScreenCreator/ScreenCreatorWizard.cs` |

**Internal.** `CuvaraTheme.OverrideDefaultStyleSheet` is `internal`; `InternalsVisibleTo` goes to
test assemblies only (`Runtime/Theme/ThemeAssemblyInfo.cs`, `Runtime/Motion/AssemblyInfo.cs`,
`Runtime/Prototype/AssemblyInfo.cs`). Not in the freeze: `Samples~/*` (5 samples) and `Tools~/*`
other than the documented CLI.

**Known breaking changes still planned before 1.0:** none declared. Sources read: `CHANGELOG.md`
(`[Unreleased]` is empty at `v0.10.0`; 0.10.0 is a platform port, 0.9.0 "Nothing existing changed",
0.8.0 "No breaking public API changes" per `Documentation~/MIGRATION-0.8.md`), `README.md`,
`Documentation~/PENPOT-BRIDGE-MOVE.md`, `Documentation~/LIFECYCLE-PLAN.md`,
`Documentation~/FIGMA-INTEGRATION.md`. Open items that touch the freeze, none breaking:

- **Phase B of the penpot bridge move** happens in the bridge repo; the optional `[Obsolete]`
  aliases are in the bridge, not here (`Documentation~/PENPOT-BRIDGE-MOVE.md` "Open items").
- **Figma node-id bindings** are "planned once a real import ..." (`Documentation~/FIGMA-INTEGRATION.md`);
  additive.
- **Hard VContainer dependency.** `package.json` declares `jp.hadashikick.vcontainer` as a required
  dependency although only two assemblies reference it. Keeping it is fine; removing it after 1.0
  changes every install, so decide before the RC.
- **README install line** still pins `#v0.8.0`; a sibling task (`D2`) corrects it.

### 3.4 Hosting-platform control-plane contract

A REST API, not a Unity package: `api/openapi.yaml` (OpenAPI 3.1, `info.version: 0.15.0`,
`servers: /v0`) in repo `Cuvara/hosting-platform` at `58ef0fe`. The repo is private and its root
`package.json` is `private: true`, so the OpenUPM and `LICENSE` criteria of section 4 do not apply to
it. Line numbers below are in `api/openapi.yaml` at `58ef0fe`.

**Frozen (proposed): conventions.** These bind every operation and are the part most expensive to
change later (`api/openapi.yaml` `info.description`, lines 1 to 112, and `components.securitySchemes`,
line 2296):

- Base path `/v0` and the bearer-token model: `Authorization: Bearer <api-token>`, independent
  `read`, `operate`, `admin`, `operator` scopes declared per operation in `x-required-scopes`, and
  tenant grants (out-of-grant objects return 404, a missing scope returns 403).
- `Idempotency-Key` on every POST and DELETE: scope of a key, 24 hour minimum reservation, `422`
  `urn:hosting-platform:problem:idempotency-key-reused`, `409` plus `Retry-After` while in flight.
- Asynchronous lifecycle: `202` plus a pollable `Operation` (`GET /operations/{operation_id}`).
- Errors are `application/problem+json` with `urn:hosting-platform:problem:*` types.
- Secret-once rules: credential reveal (`409` on any repeat) and API-token issuance
  (`urn:hosting-platform:problem:api-token-already-issued`).
- Permanent tenant ids; at most one non-deleted rpg-mmo stack per tenant.

**Frozen (proposed): operations (37 at 0.15.0).**

| Tag | operationId : method path (line of the path item) |
|-----|----------------------------------------------------|
| Hosts (operator only, 6) | `registerHost` POST `/hosts` (113); `listHosts` GET `/hosts` (194); `getHost` GET `/hosts/{host_id}` (255); `updateHostBudget` POST `/hosts/{host_id}/budget` (293); `cordonHost` POST `/hosts/{host_id}/cordon` (356); `uncordonHost` POST `/hosts/{host_id}/uncordon` (401) |
| ApiTokens (3) | `issueApiToken` POST `/api-tokens` (447); `listApiTokens` GET `/api-tokens`; `revokeApiToken` DELETE `/api-tokens/{token_id}` (523) |
| Tenants (3) | `createTenant` POST `/tenants` (564); `listTenants` GET `/tenants`; `getTenant` GET `/tenants/{tenant_id}` (681) |
| Usage (2) | `listUsage` GET `/tenants/{tenant_id}/usage` (716); `exportUsage` GET `/usage/export` (768) |
| Repositories (3) | `getRepositoryConnection`, `connectRepository`, `disconnectRepository` on `/tenants/{tenant_id}/repository-connection` (831) |
| Builds (4) | `listBuilds` GET and `createBuild` POST `/tenants/{tenant_id}/builds` (989); `getBuild` GET `/tenants/{tenant_id}/builds/{build_id}` (1173); `cancelBuild` POST `/tenants/{tenant_id}/builds/{build_id}/cancel` (1219) |
| Engine (1) | `listEngineVersions` GET `/tenants/{tenant_id}/engine-versions` (1280) |
| Stacks (9) | `listStacks`, `createStack` `/tenants/{tenant_id}/stacks` (1332); `getStack`, `deleteStack` `/tenants/{tenant_id}/stacks/{stack_id}` (1442); `startStack` POST `/tenants/{tenant_id}/stacks/{stack_id}/start` (1535); `stopStack` POST `/tenants/{tenant_id}/stacks/{stack_id}/stop` (1591); `getStackHealth` GET `/tenants/{tenant_id}/stacks/{stack_id}/health` (1648); `listStackEvents` GET `/tenants/{tenant_id}/stacks/{stack_id}/events` (1699); `revealStackCredentials` POST `/tenants/{tenant_id}/stacks/{stack_id}/credentials/reveal` (1755) |
| Releases (4) | `listReleases`, `createRelease` `/tenants/{tenant_id}/stacks/{stack_id}/releases` (1877); `getRelease` GET `/tenants/{tenant_id}/stacks/{stack_id}/releases/{release_id}` (2010); `rollbackRelease` POST `/tenants/{tenant_id}/stacks/{stack_id}/rollback` (2052) |
| Audit, Operations (2) | `listAuditEvents` GET `/audit-events` (2118); `getOperation` GET `/operations/{operation_id}` (2224) |

Schema names and fields: every `components.schemas` entry used by the operations above is frozen with its operation; the freeze covers field
names, required-ness, enum values and the documented problem types, not description wording.

**Provisional / internal (proposed).**

- The six **Hosts** operations are operator tooling for StudioHub (`Hosts` tag description:
  "Operator-only host registry"). Decide whether the 1.0 contract is the customer-facing API (Hosts
  excluded, kept as an operator API under a separate version) or the whole file.
- The server runtime is not part of the contract: tenant scripts, the runner and builder under
  `server/`, `builder/`, `tools/`.

**Known breaking changes still planned before 1.0.** The contract itself marks several decisions
as pending, and each would change behaviour that clients rely on (sources: `api/openapi.yaml` lines
68, 80, 841, 902, 963, 998, 1123, 1291, 1888, 1964, 2022, 2070, 3229, 3292; `docs/architecture.md`
line 1256; `docs/decisions/0001-hosting-service-model.md` open questions; ADR 0002 contract
versioning):

- **Separate build and release scope.** Repository, build, release and rollback operations use
  `operate` (reads use `read`) "for now"; a separate scope is "pending an owner decision". Adding a
  scope changes what existing tokens may do.
- **`setup_state` proof mechanism** for `connectRepository` is "pending an owner decision and is a
  precondition for implementation". (Contract 0.17.0 at `origin/main` makes `setup_state` optional for
  `operator` tokens, `CHANGELOG.md` there.)
- **Version prefix.** The server URL is `/v0`. Whether a 1.0 contract keeps `/v0`, moves to `/v1`
  or serves both is not decided anywhere in the sources read.
- **Engine deprecation period** after a MAJOR engine contract bump is "the owner sets (open question
  4)" (`docs/decisions/0002-customer-game-logic-deploy.md`, "Contract versioning").
- **0.16.0 to 0.19.0** (at `origin/main`) add operations and fields; the CHANGELOG calls the 0.15.0
  and 0.17.0 changes additive; 0.18.0 and 0.19.0 add operations. The freeze must be re-based on them (section 2).

### 3.5 SGL engine contract

The contract between the game server engine (`GameServer/`) and `Shared.GameLogic`. Contract
version `0.2` (`tools/sgl-template/engine-contract-version`), SGL package `com.rpgmmo.shared-gamelogic`
`0.10.0` (`backend/gameserver-dotnet/Shared.GameLogic/package.json`, Unity floor 6000.3). Authoritative
description: [`SGL-ENGINE-CONTRACT.md`](../gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md); decision:
ADR-35 and ADR-10 in [`ARCHITECTURE-DECISIONS.md`](ARCHITECTURE-DECISIONS.md).

**Frozen (proposed): the class (a) baseline, 548 signatures.**
[`contract-baseline.txt`](../gameserver-dotnet/Shared.GameLogic.Contract/contract-baseline.txt) is
the machine-readable freeze list; [`classification.tsv`](../gameserver-dotnet/Shared.GameLogic.Contract/classification.tsv)
decides which members are class (a). By namespace (counts from the generated table in
`SGL-ENGINE-CONTRACT.md`):

| Namespace | Baseline lines | What is frozen |
|-----------|---------------:|----------------|
| `Shared.GameLogic.Components` | 99 | value and component structs (`EntityState`, `Vec2`, `Vec3`, `InputData`, `MapBounds`, `StatValueData`, `StatusEffectData`, `GameEventData`), enums `EntityAction`, `GameEventType`, `GameEventFlags`, and `GameConstants.DefaultTickRate` (a `const`, 15) |
| `Shared.GameLogic.Content` | 183 | content schema types (ADR-19): `ContentDatabase`, `AbilityDefinition`, `StatusDefinition`, `ItemDefinition`, `EconomyCatalog`, `LootTableDefinition`, `VendorDefinition`, `OfferDefinition`, `LevelCurve`, `LocalizedText`, specs and enums |
| `Shared.GameLogic.EngineHooks` | 26 | `CombatHooks`, `StatusHooks`, `TuningHooks`, `ContentHooks`: names, parameter types and `in` modifiers; bodies are the customer's |
| `Shared.GameLogic.Gameplay` | 106 | command-channel payloads, opcodes and error codes (ADR-30, ADR-34): `GameplayOpcodes`, `GameplayErrors`, `ShopView`, `ResourcesChanged`, `InventoryView`, ... |
| `Shared.GameLogic.Systems` | 102 | simulation entry points with frozen signatures: `MovementSystem`, `CharacterMotor`, `ProjectileLogic`, `CombatLogic`, `AbilityLogic`, `HitboxHistory`, `StatusSet`, `ActionStateLogic`, `SnapshotFieldBits` |
| `Shared.GameLogic.World` | 32 | `MapGeometry`, `HeightField`, `StaticBox`, `Portal`, `SpawnPoint` |

Contract rules to freeze with it (SGL-ENGINE-CONTRACT.md "Versioning" and ADR 0002 in
`Cuvara/hosting-platform`): MINOR grows when the engine adds to the contract, MAJOR when a baseline
line is removed or changed; a customer build is accepted only when the majors are equal and the
customer's minor is not above the engine's; the compat check, the stub gate and the golden vectors
are the evidence.

**Not frozen.** Class (b) rule bodies and tuning constants (customer-replaceable; the engine reaches
them only through hooks, stub gate enforced); class (g) `SglIdentity` const values (generated per
build, checked by `sgl-identity --check`); `DefaultAoiRadius`, `DefaultKeyframeInterval`,
`DefaultMapWidth`, `DefaultMapHeight` (server configuration, client-only); the engine itself
(the `GameServer/` project).

**Gap in the freeze (found while writing this plan).** The baseline is built from what `GameServer/`
references. Members that only the client packages use are not in it: `com.cuvara.netcode` at
`v0.53.0` uses `MovementSystem`, `MapGeometry`, `GameConstants`, `SnapshotMerger`, `ContentDatabase`,
`CharacterMotor`, `ProjectileLogic` and `SnapshotFieldBits` (`using Shared.GameLogic.Components /
Content / Systems / World` in the package `Runtime` sources), and `com.cuvara.dots` uses `Components` and `Systems`.
`SnapshotMerger` is not a baseline type at all, nor are `AoiLogic` and `ValidationLogic` (public
static classes in `Shared.GameLogic/Systems`); for baseline types such as `MovementSystem` the
baseline holds only the members the engine calls. The doc itself records this: "A class (a) member the engine does not use yet is not
in the baseline" and ADR 0002 notes the baseline "cannot see a member that only the client packages
use". A 1.0 promise that covers the client's SGL use needs either a client-reference inventory added
to the baseline or a type-level freeze. This is an owner decision (it widens the promise).

**Known breaking changes still planned before 1.0:** none declared in the contract. Sources read:
`SGL-ENGINE-CONTRACT.md` (whole file), `Shared.GameLogic/CHANGELOG.md`, ADR-35 "Follow-ups" and
ADR-10 in `ARCHITECTURE-DECISIONS.md`. Things that need an owner call:

- **Contract 0.2 to 1.0 is a MAJOR bump** by the rule above, so every customer repository that
  declares `0.x` must re-declare (the builder requires equal majors). Decide whether the contract
  version jumps at the RC or stays 0.x while the packages go 1.0.
- **Package id.** SGL ships as `com.rpgmmo.shared-gamelogic`, not under the `com.cuvara.*` scope the
  three packages will use on OpenUPM, and Netcode and DOTS key their `versionDefines` on that id.
  Renaming it after 1.0 breaks every consumer; decide now whether it stays.
- **Distribution and licence.** Netcode declares SGL only as `x-manualDependencies` (a git URL), which
  UPM does not resolve, and `Cuvara/rpg-mmo-server` has no `LICENSE` file (`gh repo view` reports no
  licence). The 1.0 install story for SGL is not written anywhere yet.
- **CHANGELOG headings.** `Shared.GameLogic/CHANGELOG.md` lists the engine hooks under `[Unreleased]`
  while `package.json` and tag `sgl-v0.10.0` say 0.10.0; the release heading must be fixed before
  an RC tag.
- **Follow-ups open in ADR-35:** none beyond the tag and pin bump, which are done (`sgl-v0.10.0`
  exists).

## 4. RC exit criteria

An RC may be cut, and 1.0 may be tagged, only when every row is true for the commit to be tagged.
Status column is the state at the planning refs (section 2) unless noted.

| # | Criterion | Applies to | State at planning refs |
|---|-----------|------------|------------------------|
| E1 | MIT `LICENSE` file present in the package root, holder `Cuvara`, same text in all three | netcode, dots, uitoolkit | dots: present (`LICENSE`, `MIT License ... Copyright (c) 2026 Cuvara`). Netcode and UIToolkit: **absent** at `v0.53.0` and `v0.10.0` although `package.json` says `MIT`; `gh repo view` reports no licence for either. Sibling tasks `nc-license-install` and `ui-license-install` add them; they reach a tag only with the next release |
| E2 | Package listed on OpenUPM and installable by scoped registry (`com.cuvara` plus dependency scopes) | netcode, dots, uitoolkit | not listed; the submission file per package is being prepared by the sibling install-docs tasks. The PR to `openupm/openupm` is a human gate |
| E3 | `Documentation~/SUPPORT-POLICY.md` published per package | netcode, dots, uitoolkit | absent in all three. dots has `Documentation~/SUPPORT-MATRIX.md` (feature classification, not a policy). Each policy must restate the Frozen / Provisional lists of section 3 |
| E4 | Compatibility matrix `backend/docs/PACKAGE-COMPATIBILITY.md` published and agrees with the pins: engine contract x netcode, dots, uitoolkit, SGL, Unity | all | being written by the sibling task `compat-matrix`; it may land separately from this file (so it is not a link here and the link must be added when it exists). It must also reconcile SGL's Unity floor 6000.3 with the 6000.6 floor of the three packages |
| E5 | CI green on each package's default branch at the RC commit (Netcode `develop`, UnityDots `main`, UIToolkit `main`; hosting-platform `main`; this repo `develop`) | all | green at the planning refs (section 2); must be re-read at the RC commit |
| E6 | Migration notes from the current 0.x to 1.0 in each CHANGELOG, old and new call side by side | all | dots and uitoolkit have the form (`### Migration` in 0.35.0, `MIGRATION-0.8.md`); netcode has no Migration section for 0.53.0; SGL has none |
| E7 | CHANGELOG release headings correct (no `[Unreleased]` content that is already tagged) | all | SGL fails today (see 3.5); the other three are clean |
| E8 | Freeze list and tier assignments approved by the owner, and this document set to `Accepted` | all | **approved** by the owner blanket approval of 2026-12-22 (gate `owner-approval`); the status line reads Approved |
| E9 | Public surface matches the approved list: every type moved to `internal` in 3.1 is done, `README` install sections show the OpenUPM route and the current version | netcode, dots, uitoolkit | open |
| E10 | Docs agree with the source: dots `ROADMAP.md` and `SUPPORT-MATRIX.md` reconciled (3.2); `documentationUrl` set in `package.json` (empty in all three) | dots, others | open |
| E11 | Hosting contract: freeze list re-based on `origin/main` (0.19.0 or later), pending-owner-decision items in 3.4 decided, `info.version` set to the RC value | hosting | open |
| E12 | SGL: client-reference gap in 3.5 decided, contract version decision made, `contract-baseline.txt` regenerated if the contract changes (`SGL_CONTRACT_REGEN=1`) | SGL | open |
| E13 | RC soak: the RC tags pinned in `IndieRPGMMOAdventure` (pin-bump) and in the hosting builder, with no contract or API change between RC and 1.0 other than fixes | all | open |

## 5. Target dates (approved 2026-12-22)

**The dates below were written as proposals and are approved by the owner blanket approval of
2026-12-22 (gate `owner-approval`).**

Inputs, and how reliable each is:

- Public launch of the hosting platform: **about 2027-02-22 (Monday), Sprint 10**. This comes from
  the task brief for this plan. I could not find a dated sprint map in the sources I read: the
  `hosting-platform` checkout at `58ef0fe` only dates its own Sprint 4 (starts 2027-01-19, two weeks,
  ends 2027-02-01, `docs/rental-mvp-backlog.md`), and sprint numbering of the two lists may differ.
  The owner should confirm the launch date; every date below is expressed relative to it.
- Today is 2026-12-22. Package tags are irreversible once published (UnityDots `Documentation~/RELEASE.md`
  step 6: "`npm publish` cannot be undone: tag once, after CI is green on exactly that commit").
- OpenUPM review latency is not known to me; the plan assumes it needs time and puts the submission
  early.

| Target date | Milestone | Reason |
|-----------------|-----------|--------|
| 2027-01-12 (Tue) | Gate `owner-approval`: freeze list, tiers and these dates were approved early, by the blanket approval of 2026-12-22; this date is the latest point to decide the open questions of section 3 | Leaves the pre-RC work below its own four weeks, and decides the open questions of section 3 before code moves |
| 2027-01-15 (Fri) | Next 0.x tags carrying `LICENSE` (netcode, uitoolkit) and the install docs; owner opens the OpenUPM PRs | The listing is an exit criterion (E2) and its lead time is unknown, so it should not wait for the RC |
| 2027-01-15 to 2027-02-05 | Pre-RC work: trim public surface (E9), migration notes (E6), SUPPORT-POLICY and compatibility matrix (E3, E4), hosting and SGL decisions (E11, E12) | Everything that is a breaking change must land before the RC, not after |
| **2027-02-08 (Mon) or 2027-02-09 (Tue)** | **RC cut.** Pre-release tags on all three packages, SGL and the contract, in Sprint 10 | About two weeks before launch, so the platform launches on code that has had an RC soak |
| 2027-02-09 to 2027-02-22 | RC soak: RC pinned in the client and the hosting builder; fixes only, no API change (E13) | One full two-week sprint of use on the launch candidate |
| 2027-02-22 (Mon) | Public launch (about) | Input date |
| **2027-02-23 (Tue)** | **1.0 tags**, at the earliest the day after launch, only if every exit criterion holds | "At or after launch": the platform's first day in public is the last test of the RC, and an `npm publish` cannot be taken back, so 1.0 follows evidence, not the calendar |

Fallbacks: if an exit criterion is open on 2027-02-05, move the RC cut, not the criterion; the
launch then runs on the last 0.x tags and the 1.0 tag follows the RC soak by at least five working
days. The RC version form (for example `1.0.0-rc.1` in `package.json` `version`) must be checked
against Unity Package Manager and OpenUPM tag rules before the first RC tag; I did not verify it.

## 6. Scope decisions

- **UnityVFX (`com.cuvara.vfx`) stays private and is not part of 1.0.** Owner decision of
  **2026-12-22**. It gets no freeze list, no OpenUPM submission, no `SUPPORT-POLICY.md` under this
  plan and no `LICENSE` change; the repo (`Cuvara/UnityVFX`, private) is untouched by this plan. A
  later plan may revisit it.
- **`Packages/com.gdk.*` is out of scope.** `com.cuvara.uitoolkit` deliberately does not reference
  `com.gdk.core` (`x-nonDependencies` in its `package.json`), and nothing in this plan changes those
  packages.
- **Only the five surfaces in section 1 are in 1.0.** Other repos and the client project
  (`IndieRPGMMOAdventure`) are consumers, not surfaces; they move pins through the `pin-bump`
  process when a tag exists.

## 7. Human gates

Agents prepare; the owner decides and pushes.

| Gate | Who | What |
|------|-----|------|
| `owner-approval` | owner | Approves the freeze lists and tier assignments of section 3, the unresolved decisions named there (encoding default, Crypto and Json visibility, hosting `/v0` prefix and scopes, SGL package id and licence, engine contract version, client-reference baseline gap) and the dates of section 5. Met by the owner blanket approval of 2026-12-22: this document is **Approved**. |
| `tag-push` | owner only | Every tag: the 0.x tags that carry `LICENSE`, the RC tags and the 1.0 tags, for each package and for SGL. Tags trigger each package's `release.yml` (for UnityDots and UIToolkit this includes an npm publish to GitHub Packages that cannot be undone; read each `release.yml` before the first tag). No agent tags, releases or publishes. |
| `openupm-submission` | owner | Opens the pull request to `openupm/openupm` for each package from the prepared `Documentation~/OPENUPM.md`. No agent opens an outward PR. |
| `rc-promotion` (proposed addition) | owner | Go or no-go to turn the RC into 1.0 after the soak. The brief names the three gates above; this fourth one is proposed here because 1.0 must not tag itself. |

Nothing in this plan edits `ARCHITECTURE-DECISIONS.md`, creates a tag or release, or bumps a
`package.json` version.
