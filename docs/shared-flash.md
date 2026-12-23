# Shared DeepSeek Flash

This optional deployment setting lets every active signed-in account use
DeepSeek Harness in chats and workflows on the server host. It does not grant
access to projects or Git repositories. Personal DSH keys take precedence.
Remote runners and isolated network namespaces cannot reach the loopback relay.

Install dsh on the service PATH. Set LOOPFORGE_SHARED_FLASH=1 and
LOOPFORGE_SHARED_BASE_URL to the HTTPS OpenAI-compatible API base ending in
/v1. Pass the upstream token as one line on standard input at startup.
For systemd, use StandardInput=file:/etc/loopforge/shared.token with a
root-owned mode 0600 file. Restart after replacing the token. To disable,
remove both settings and the input override, then restart the service.

Select DeepSeek Harness and deepseek-flash. The relay only accepts chat
completions for that model and rechecks the account on every request.
It logs account ID and upstream status. A local bearer ticket expires after
one hour. Long runs may need to be restarted. Treat native execution hosts
as trusted. Configure budget controls at the provider if required.
