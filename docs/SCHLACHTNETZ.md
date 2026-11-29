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
