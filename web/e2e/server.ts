import { spawn, type ChildProcess } from 'node:child_process'
import { closeSync, mkdirSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import net from 'node:net'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

/**
 * One real `chronicle serve` per spec file and project, each with its own port
 * and a fresh data directory, so specs never see each other's data.
 *
 *   CHRONICLE_BIN   the binary (default ../bin/chronicle, from `make web build`)
 *   E2E_DATA_DIR  where the data directories go (default web/.e2e)
 */

const here = path.dirname(fileURLToPath(import.meta.url))
const BIN = process.env.CHRONICLE_BIN ?? path.join(here, '..', '..', 'bin', 'chronicle')
const DATA_ROOT = process.env.E2E_DATA_DIR ?? path.join(here, '..', '.e2e')

export const ADMIN = { username: 'admin', password: 'e2e-admin-password' }

export interface ChronicleServer {
  url: string
  stop: () => Promise<void>
}

const running = new Set<ChildProcess>()
// A worker that dies without tearing down its fixtures must not leave servers behind.
process.on('exit', () => {
  for (const c of running) c.kill('SIGKILL')
})

function freePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const s = net.createServer()
    s.unref()
    s.on('error', reject)
    s.listen(0, '127.0.0.1', () => {
      const port = (s.address() as net.AddressInfo).port
      s.close(() => resolve(port))
    })
  })
}

async function ready(url: string, child: ChildProcess, logFile: string): Promise<void> {
  const deadline = Date.now() + 20_000
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(`chronicle serve exited with ${child.exitCode}:\n${tail(logFile)}`)
    try {
      if ((await fetch(`${url}/readyz`)).ok) return
    } catch {
      // not listening yet
    }
    await new Promise((r) => setTimeout(r, 50))
  }
  throw new Error(`chronicle serve did not become ready at ${url}:\n${tail(logFile)}`)
}

const tail = (file: string) => readFileSync(file, 'utf8').split('\n').slice(-20).join('\n')

export interface ServerOptions {
  /** YAML written to chronicle.yaml in the server's directory. */
  config?: string
  /** More environment variables, such as the secrets the YAML refers to. */
  env?: Record<string, string>
}

/** startServer starts Chronicle on a free port with a fresh data directory named after `name`. */
export async function startServer(name: string, o: ServerOptions = {}): Promise<ChronicleServer> {
  const dir = path.join(DATA_ROOT, name)
  rmSync(dir, { recursive: true, force: true })
  mkdirSync(dir, { recursive: true })
  if (o.config) writeFileSync(path.join(dir, 'chronicle.yaml'), o.config)
  const logFile = path.join(dir, 'server.log')
  const listen = `127.0.0.1:${await freePort()}`
  const url = `http://${listen}`
  const fd = openSync(logFile, 'a')
  // Settings of the developer's own Chronicle must not leak into the tests.
  const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !k.startsWith('CHRONICLE_')))
  const child = spawn(BIN, ['serve'], {
    cwd: dir,
    stdio: ['ignore', fd, fd],
    env: {
      ...env,
      ...o.env,
      CHRONICLE_HTTP_LISTEN: listen,
      CHRONICLE_HTTP_EXTERNAL_URL: url,
      CHRONICLE_DATA_DIR: path.join(dir, 'data'),
      CHRONICLE_BOOTSTRAP_USERNAME: ADMIN.username,
      CHRONICLE_BOOTSTRAP_PASSWORD: ADMIN.password,
    },
  })
  closeSync(fd)
  running.add(child)
  child.on('exit', () => running.delete(child))
  try {
    await ready(url, child, logFile)
  } catch (e) {
    child.kill('SIGKILL')
    throw e
  }
  const stop = () =>
    new Promise<void>((resolve) => {
      if (child.exitCode !== null || child.signalCode !== null) return resolve()
      const t = setTimeout(() => child.kill('SIGKILL'), 5_000)
      child.once('exit', () => {
        clearTimeout(t)
        resolve()
      })
      child.kill('SIGTERM')
    })
  return { url, stop }
}
