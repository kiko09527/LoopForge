import nacl from "tweetnacl";

// Encrypt the replacement key before it leaves the browser. Bind it to
// the exact project, gateway and revision the owner is editing.
window.sealSharedModelKey = (key, publicKey, project, baseUrl, revision) => {
  const recipient = Uint8Array.from(atob(publicKey), c => c.charCodeAt(0));
  const sender = nacl.box.keyPair();
  const nonce = nacl.randomBytes(nacl.box.nonceLength);
  const payload = new TextEncoder().encode(JSON.stringify({key, project, baseUrl, revision}));
  const box = nacl.box(payload, nonce, recipient, sender.secretKey);
  sender.secretKey.fill(0);
  payload.fill(0);
  return btoa(String.fromCharCode(...sender.publicKey, ...nonce, ...box));
};
