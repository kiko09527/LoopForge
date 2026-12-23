# Shared chat model

Set LOOPFORGE_SHARED_FLASH=1, LOOPFORGE_SHARED_PROJECT to the sponsoring
project ID, LOOPFORGE_SHARED_MODEL to an initial model ID, and
LOOPFORGE_SHARED_BASE_URL to an HTTPS OpenAI Chat Completions API base.
Install dsh on the service PATH. Pass one bootstrap token on standard input,
for example via systemd StandardInput=file:/etc/loopforge/shared.token
with a root-owned mode 0600 file. Keep the configured credential keyring
available across upgrades. Serve the UI over HTTPS.

Only the sponsoring project owner can test and save changes in the project's
Shared Model tab. All active signed-in users can use this model on the
server host. Personal credentials remain separate. Changing the gateway
requires a replacement key. Leave the password field empty to keep the key
for the same endpoint. A saved replacement is encrypted in platform settings
and takes precedence over the bootstrap key. Keep the bootstrap file for
startup. Refresh the workbench to load changes.

The relay checks the account and configured model on every request.
Saving settings invalidates outstanding tickets. Local tickets expire after
one hour. Remote runners and isolated networks cannot reach the local relay.
