# Schlachtruf / Schlachtecho

Two dedicated Discord applications share one continuously running Go process. Schlachtruf captures only informed opt-in role members in a fixed, approved voice channel; Schlachtecho plays the mixed live streams in an independently approved voice channel. No session codes or slash commands. No audio files are created.

## One-time setup

1. Rotate previously documented bot tokens. Store only in the hosting service's protected environment. The two applications must have different bot IDs. Enable Server Members Intent in both Discord applications (or obtain Discord approval if required).
2. Invite the required bot to each approved server using the Discord installation link. Grant View Channel / Connect, and Speak for Schlachtecho. Do not grant Administrator.
3. Create separate voice channels for capture and playback. Clearly label capture channels as live cross-server broadcasts and inform users which partner servers receive them. Create a dedicated opt-in role, granted only with each speaker's informed consent. Removing the role stops admitting new audio.
4. Configure the approved channel and role IDs centrally once using the values in .env.example. Restart the service when changing bindings. A single invite alone cannot select a voice channel or authorize an unknown server.
5. Build and start the dedicated voice-network branch on a persistent host with UDP access and DAVE/Opus dependencies (see Dockerfile). Both bots will join approved channels automatically; failed connections are retried. Do not run these tokens concurrently in another process.

## Required acceptance tests before production

- Build the repository and run Go unit tests, including the network binding and local/remote routing tests.
- Confirm the two applications join separate configured channels.
- Confirm two consenting speakers in one capture channel and two capture guilds can speak concurrently.
- Confirm both local and remote playback channels receive the mix.
- Confirm unknown members, bots, revoked roles, unapproved channels and unapproved servers never relay audio.
- Move and disconnect each bot; ensure the old attachment stops and the configured channel reconnects. Restart the host; verify recovery.
- Verify the official installation links identify the intended applications and that the homepage links point at them.
- No production release before a successful real Discord acceptance test.

Current limitations: one channel per bot per guild; manually approved partner bindings; no persistent audio or web control API in this mode. Deployment and live acceptance need the hosting service and Discord administrator.

## Self-service channel registration (development branch)

The legacy mode remains unchanged unless a guild is explicitly added to NETWORK_SELF_SERVICE_GUILD_IDS. For each admitted guild, administrators independently install either bot and create exactly one of these ordinary voice channels (the Discord name is the persistent configuration):

- **Schlachtruf - LIVE an die Allianz** — all human participants in this visibly labelled live-broadcast room may transmit to the alliance; no individual caller role. Administrators must inform participants before joining, including the receiving servers. No other voice room is captured.
- **Schlachtecho - Allianz LIVE** — playback only; no microphone capture.

The service discovers the channels automatically within its reconciliation cycle. Rename or delete a marked room to disable that endpoint; duplicate matching names disable that endpoint rather than choosing an arbitrary room. Removing the bot or guild access also disables the endpoint. A newly admitted guild does not require central channel IDs or changes when its channel changes. The guild admission list remains an operator-controlled security boundary; installing a public bot is not an entitlement to hear the network. The old role-based fixed endpoints still work for guilds outside the new list.

Invite Schlachtruf: https://discord.com/oauth2/authorize?client_id=1576353219985281266&scope=bot&permissions=1049600

Invite Schlachtecho: https://discord.com/oauth2/authorize?client_id=1576365057552556163&scope=bot&permissions=3146752

Before moving an existing guild to self-service, create the labelled room(s), notify users and ensure bot permissions. The old web start/stop control is not available in automatic network mode. Run CI and perform live tests for parallel speakers, multiple senders, duplicate/renamed rooms, bot removal, restart and unknown guild rejection. Review the upstream Elastic License 2.0 before external rollout. Rotate the previously exposed credentials. No deployment until reviewed.

### Runtime partner admission

When ALLIANCE_CONTROL_KEY (at least 32 characters) and the existing control port are configured, network mode exposes POST /voice-connect/v1/partners behind the existing TLS proxy. Only the authenticated portal server may call list/approve/revoke. The operator approves a Discord guild once in the admin panel; partners install and label their own rooms without further help or host configuration. Changes are persisted atomically in STORE_PATH.network-partners.json (same persistent volume as STORE_PATH). Runtime approvals and revocations override the environment defaults; revocation blocks legacy and self-service endpoints. Existing legacy guilds are not switched until explicitly approved for self-service, so first create the visibly labelled channels. No open admission via public install links. If the persistent volume or key is unavailable, the administration feature is not verified for production. The old start/stop endpoint is not served in automatic mode.

## Discord command mode
All players on admitted guilds may use /join in their current voice channel; /leave disconnects and /status reports status. No required channel names. Schlachtruf /start explicitly enables the invoking person's live transmission. Up to five optional Discord user selections nominate other speakers, who must run /start themselves. /stop stops self; /stop user or /stop all:true requires session initiator or server admin for other voices. Consent clears on channel move, leave or service restart. Channel IDs and leave decisions persist beside STORE_PATH. Existing legacy fixed bindings remain until a command overrides them; label-only automatic discovery is replaced. Schlachtecho is receive-only; no listener roles. Existing server admission remains enforced. Never broadcast without informing participants and obtaining speaker consent. Discord allows one voice connection per bot per guild; use separate channels for send and receive. Live acceptance required before changing hosting branch.
