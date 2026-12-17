/**
 * The server allows style elements only with the nonce of the page. Libraries
 * that create them while running get it from here. Import this module before
 * any other: react-remove-scroll (under Radix) reads the global on first use.
 */
export const cspNonce = document.querySelector<HTMLMetaElement>('meta[name="csp-nonce"]')?.content || undefined

if (cspNonce) (globalThis as { __webpack_nonce__?: string }).__webpack_nonce__ = cspNonce
