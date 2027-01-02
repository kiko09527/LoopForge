# Shared chat model

Platform administrators maintain the default in Settings → Platform management → Shared model.
A project owner or platform administrator can save an override or restore inheritance in Settings → Project configuration → Shared model.
Unconfigured platforms offer no default model. A project with its own gateway and key works independently.
Changing just the model ID keeps using the platform key at the same gateway. Clearing, disabling or moving
the platform gateway stops this use until a matching key is available. Disabling a project override
does not enable fallback. Personal credentials stay separate and take priority.

Install dsh on the service PATH, serve the UI over HTTPS and keep a persistent credential keyring.
The relay can start empty. LOOPFORGE_SHARED_FLASH=0 disables the relay entirely.
Existing installations with LOOPFORGE_SHARED_FLASH=1 can retain their HTTPS LOOPFORGE_SHARED_BASE_URL,
LOOPFORGE_SHARED_MODEL, and bootstrap token supplied via standard input. The previous LOOPFORGE_SHARED_PROJECT
value locates legacy settings only. Saving or clearing the platform default writes a dedicated platform record
that takes precedence over the legacy settings on restart.

Only supply a replacement key for an authorized HTTPS gateway. A changed gateway requires a new key.
The service encrypts replacements at rest. The relay checks the account, project membership and model on each
request. Saving a project invalidates only that project's tickets. Platform changes invalidate tickets
for the platform and projects using its credentials. Tickets expire after one hour.
