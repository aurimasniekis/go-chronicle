import { execFileSync } from 'node:child_process'
import { createHash, createSign, generateKeyPairSync, randomBytes, type KeyObject } from 'node:crypto'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import https from 'node:https'
import os from 'node:os'
import path from 'node:path'

/**
 * A fake OpenID Connect provider for the single sign-on specs: HTTPS with a
 * throw-away certificate (Chronicle refuses a plain http issuer), discovery,
 * keys, an authorization endpoint that approves at once and a token endpoint
 * that checks PKCE and the client. The subject it vouches for is `subject`.
 */
export interface FakeIdP {
  issuer: string
  clientId: string
  clientSecret: string
  /** PEM file of the certificate, for SSL_CERT_FILE of the server. */
  certFile: string
  subject: string
  close: () => Promise<void>
}

const b64 = (b: Buffer | string) => Buffer.from(b).toString('base64url')

export async function startIdP(): Promise<FakeIdP> {
  const dir = mkdtempSync(path.join(os.tmpdir(), 'chronicle-idp-'))
  const keyFile = path.join(dir, 'key.pem')
  const certFile = path.join(dir, 'cert.pem')
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', keyFile, '-out', certFile, '-days', '2', '-subj', '/CN=localhost', '-addext', 'subjectAltName=DNS:localhost,IP:127.0.0.1'], { stdio: 'ignore' })

  const signing = generateKeyPairSync('rsa', { modulusLength: 2048 })
  const jwk = { ...(signing.publicKey as KeyObject).export({ format: 'jwk' }), kid: 'k1', alg: 'RS256', use: 'sig' }
  const idp = { clientId: 'chronicle-e2e', clientSecret: 'e2e-client-secret', subject: 'e2e-subject-1' }
  const grants = new Map<string, { nonce: string; challenge: string; redirect: string }>()
  let issuer = ''

  const json = (res: import('node:http').ServerResponse, body: unknown, status = 200) => {
    res.writeHead(status, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify(body))
  }
  const server = https.createServer({ key: readFileSync(keyFile), cert: readFileSync(certFile) }, (req, res) => {
    const url = new URL(req.url ?? '/', issuer)
    if (url.pathname === '/.well-known/openid-configuration')
      return json(res, {
        issuer,
        authorization_endpoint: issuer + '/authorize',
        token_endpoint: issuer + '/token',
        jwks_uri: issuer + '/jwks',
        response_types_supported: ['code'],
        subject_types_supported: ['public'],
        id_token_signing_alg_values_supported: ['RS256'],
        code_challenge_methods_supported: ['S256'],
        token_endpoint_auth_methods_supported: ['client_secret_basic', 'client_secret_post'],
      })
    if (url.pathname === '/jwks') return json(res, { keys: [jwk] })
    if (url.pathname === '/authorize') {
      const q = url.searchParams
      const redirect = new URL(q.get('redirect_uri') ?? '')
      if (q.get('client_id') !== idp.clientId || q.get('code_challenge_method') !== 'S256') {
        res.writeHead(400).end('bad request')
        return
      }
      const code = randomBytes(18).toString('base64url')
      grants.set(code, { nonce: q.get('nonce') ?? '', challenge: q.get('code_challenge') ?? '', redirect: redirect.toString() })
      redirect.searchParams.set('state', q.get('state') ?? '')
      redirect.searchParams.set('code', code)
      res.writeHead(302, { Location: redirect.toString() }).end()
      return
    }
    if (url.pathname === '/token' && req.method === 'POST') {
      const chunks: Buffer[] = []
      req.on('data', (c: Buffer) => chunks.push(c))
      req.on('end', () => {
        const form = new URLSearchParams(Buffer.concat(chunks).toString())
        const basic = /^Basic (.+)$/.exec(req.headers.authorization ?? '')
        const [id, secret] = basic ? Buffer.from(basic[1], 'base64').toString().split(':').map(decodeURIComponent) : [form.get('client_id'), form.get('client_secret')]
        const g = grants.get(form.get('code') ?? '')
        grants.delete(form.get('code') ?? '')
        if (id !== idp.clientId || secret !== idp.clientSecret) return json(res, { error: 'invalid_client' }, 401)
        const verifier = createHash('sha256')
          .update(form.get('code_verifier') ?? '')
          .digest('base64url')
        if (!g || g.challenge !== verifier || g.redirect !== form.get('redirect_uri')) return json(res, { error: 'invalid_grant' }, 400)
        const access = randomBytes(18).toString('base64url')
        const now = Math.floor(Date.now() / 1000)
        const claims = {
          iss: issuer, sub: idp.subject, aud: idp.clientId, exp: now + 600, iat: now, auth_time: now, nonce: g.nonce,
          at_hash: createHash('sha256').update(access).digest().subarray(0, 16).toString('base64url'),
          email: 'person@example.com', email_verified: true, name: 'Test Person',
        }
        const head = b64(JSON.stringify({ alg: 'RS256', typ: 'JWT', kid: 'k1' })) + '.' + b64(JSON.stringify(claims))
        const sig = createSign('RSA-SHA256').update(head).sign(signing.privateKey).toString('base64url')
        json(res, { access_token: access, token_type: 'Bearer', expires_in: 600, id_token: head + '.' + sig })
      })
      return
    }
    res.writeHead(404).end()
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const port = (server.address() as import('node:net').AddressInfo).port
  issuer = `https://127.0.0.1:${port}`
  return {
    ...idp,
    issuer,
    certFile,
    close: () =>
      new Promise<void>((resolve) => {
        server.close(() => {
          rmSync(dir, { recursive: true, force: true })
          resolve()
        })
        server.closeAllConnections()
      }),
  }
}
