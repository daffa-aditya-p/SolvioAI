import { spawn } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import { setTimeout as delay } from 'node:timers/promises';

export const DEFAULT_AGENT_BIN =
  '/home/antigravity/daffa-aditya-p/SolvioAI/bin/solvio-agent';

const SAFE_OS_ENV_KEYS = [
  'PATH',
  'HOME',
  'TMPDIR',
  'LANG',
  'LC_ALL',
  'USER',
  'TZ',
];

/**
 * Resolves and verifies the compiled agent binary exists and is executable.
 * Fails fast with an explicit error (never silently skips).
 */
export function resolveAgentBinary(binPath) {
  const candidate = binPath || process.env.SOLVIO_AGENT_BIN || DEFAULT_AGENT_BIN;
  if (!candidate || typeof candidate !== 'string') {
    throw new Error(
      'Invalid agent binary path. Build it via `go build -o bin/solvio-agent ./cmd/agent` or set SOLVIO_AGENT_BIN.',
    );
  }
  let stat;
  try {
    stat = fs.statSync(candidate);
  } catch (err) {
    throw new Error(
      `Agent binary not found at "${candidate}". Build it via \`go build -o bin/solvio-agent ./cmd/agent\` or set SOLVIO_AGENT_BIN=/path/to/solvio-agent. (${err.message})`,
    );
  }
  if (!stat.isFile()) {
    throw new Error(
      `Agent binary path "${candidate}" is not a regular file. Build it via \`go build -o bin/solvio-agent ./cmd/agent\` or set SOLVIO_AGENT_BIN.`,
    );
  }
  try {
    fs.accessSync(candidate, fs.constants.X_OK);
  } catch (err) {
    throw new Error(
      `Agent binary at "${candidate}" is not executable. Run \`chmod +x "${candidate}"\` or rebuild via \`go build -o bin/solvio-agent ./cmd/agent\`. (${err.message})`,
    );
  }
  return candidate;
}

export function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.once('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      const port = addr && typeof addr === 'object' ? addr.port : 0;
      srv.close((closeErr) => {
        if (closeErr) reject(closeErr);
        else resolve(port);
      });
    });
  });
}

function buildIsolatedEnv(port, userEnv = {}, envUnset = []) {
  const env = {};
  for (const key of SAFE_OS_ENV_KEYS) {
    if (process.env[key] !== undefined) {
      env[key] = process.env[key];
    }
  }
  // Safe isolated defaults — inherited GEMINI_*, GOOGLE_GENAI_USE_*, CORE_TO_AGENT_*,
  // AGENT_TO_CORE_*, CORE_BACKEND_BASE_URL, AGENT_EXECUTION_MODE, PORT, HOST are excluded
  // because we start from the minimal OS allowlist above.
  env.HOST = '127.0.0.1';
  env.PORT = String(port);

  for (const [k, v] of Object.entries(userEnv)) {
    if (v === undefined || v === null) {
      delete env[k];
    } else {
      env[k] = String(v);
    }
  }

  for (const key of envUnset) {
    delete env[key];
  }

  return env;
}

function httpRequest(baseUrl, pathname, opts = {}) {
  const url = new URL(pathname, baseUrl);
  const method = (opts.method || 'GET').toUpperCase();
  const headers = { ...(opts.headers || {}) };
  let payload = null;

  if (opts.rawBody !== undefined && opts.rawBody !== null) {
    payload = Buffer.isBuffer(opts.rawBody)
      ? opts.rawBody
      : Buffer.from(String(opts.rawBody), 'utf8');
  } else if (opts.body !== undefined) {
    payload = Buffer.from(JSON.stringify(opts.body), 'utf8');
    if (!Object.keys(headers).some((k) => k.toLowerCase() === 'content-type')) {
      headers['Content-Type'] = 'application/json';
    }
  }

  if (payload !== null && !Object.keys(headers).some((k) => k.toLowerCase() === 'content-length')) {
    headers['Content-Length'] = String(payload.byteLength);
  }

  const timeoutMs = opts.timeoutMs ?? 10000;

  return new Promise((resolve, reject) => {
    const req = http.request(
      {
        protocol: url.protocol,
        hostname: url.hostname,
        port: url.port,
        path: `${url.pathname}${url.search}`,
        method,
        headers,
        agent: false,
      },
      (res) => {
        const chunks = [];
        res.on('data', (chunk) => chunks.push(chunk));
        res.on('end', () => {
          const rawBody = Buffer.concat(chunks).toString('utf8');
          let json = null;
          if (rawBody.trim().length > 0) {
            try {
              json = JSON.parse(rawBody);
            } catch {
              json = null;
            }
          }
          resolve({
            status: res.statusCode ?? 0,
            headers: { ...res.headers },
            rawBody,
            json,
          });
        });
        res.on('error', reject);
      },
    );

    req.setTimeout(timeoutMs, () => {
      req.destroy(new Error(`HTTP request timed out after ${timeoutMs}ms: ${method} ${pathname}`));
    });
    req.on('error', reject);
    if (payload !== null) {
      req.write(payload);
    }
    req.end();
  });
}

function normalizeSecretEntries(secrets) {
  if (!secrets) return [];
  if (Array.isArray(secrets)) {
    return secrets
      .map((val, idx) => ({ label: `secret[${idx}]`, value: val }))
      .filter((e) => typeof e.value === 'string' && e.value.length > 0);
  }
  if (typeof secrets === 'object') {
    return Object.entries(secrets)
      .map(([label, value]) => ({ label, value }))
      .filter((e) => typeof e.value === 'string' && e.value.length > 0);
  }
  return [];
}

/**
 * Spawns the compiled agent binary (or executable stub in self-checks) on an ephemeral port
 * with an isolated environment, waits for /health/live, captures logs, and provides clean teardown.
 */
export async function startAgent(options = {}) {
  const binary = resolveAgentBinary(options.binPath);
  const args = Array.isArray(options.args) ? options.args : [];
  const port = options.port ?? (await getFreePort());
  const host = options.env?.HOST ?? '127.0.0.1';
  const baseUrl = `http://${host}:${port}`;
  const env = buildIsolatedEnv(port, options.env, options.envUnset);
  const readyPath = options.readyPath ?? '/health/live';
  const startupTimeoutMs = options.startupTimeoutMs ?? 10000;
  const skipWaitForLive = Boolean(options.skipWaitForLive);

  const stdoutChunks = [];
  const stderrChunks = [];
  let exited = false;
  let exitInfo = null;
  let stopPromise = null;
  let spawnError = null;

  const child = spawn(binary, args, {
    env,
    cwd: options.cwd,
    stdio: ['ignore', 'pipe', 'pipe'],
  });

  child.stdout?.on('data', (chunk) => stdoutChunks.push(chunk));
  child.stderr?.on('data', (chunk) => stderrChunks.push(chunk));

  const getStdout = () => Buffer.concat(stdoutChunks).toString('utf8');
  const getStderr = () => Buffer.concat(stderrChunks).toString('utf8');
  const getLogs = () => ({ stdout: getStdout(), stderr: getStderr() });

  const exitEventPromise = new Promise((resolve) => {
    child.once('error', (err) => {
      spawnError = err;
      exited = true;
      exitInfo = { exitCode: null, signal: null, error: err };
      resolve(exitInfo);
    });
    child.once('exit', (code, signal) => {
      exited = true;
      exitInfo = { exitCode: code, signal };
      resolve(exitInfo);
    });
  });

  const closeEventPromise = new Promise((resolve) => {
    child.once('close', () => resolve());
  });

  // Failsafe cleanup on parent process exit (removed on normal stop()).
  const onParentExit = () => {
    if (!exited && child.pid) {
      try {
        child.kill('SIGKILL');
      } catch {
        // Ignore if already gone
      }
    }
  };
  process.once('exit', onParentExit);

  async function stop(signal = 'SIGTERM', timeoutMs = 12000) {
    if (stopPromise) return stopPromise;
    stopPromise = (async () => {
      const startMs = Date.now();
      let timedOut = false;

      if (!exited && child.pid) {
        let killTimer;
        try {
          child.kill(signal);
        } catch {
          // Process may have exited concurrently
        }

        const timeoutPromise = new Promise((resolve) => {
          killTimer = setTimeout(() => {
            timedOut = true;
            if (!exited && child.pid) {
              try {
                child.kill('SIGKILL');
              } catch {
                // Ignore
              }
            }
            resolve('timeout');
          }, timeoutMs);
          killTimer.unref?.();
        });

        await Promise.race([exitEventPromise, timeoutPromise]);
        if (killTimer) clearTimeout(killTimer);
        if (timedOut) {
          // Wait briefly for SIGKILL to reap the process
          let reapTimer;
          await Promise.race([
            exitEventPromise,
            new Promise((resolve) => {
              reapTimer = setTimeout(resolve, 2000);
              reapTimer.unref?.();
            }),
          ]);
          if (reapTimer) clearTimeout(reapTimer);
        }
      } else {
        await exitEventPromise;
      }

      // Allow stdout/stderr buffers to finish flushing without hanging if a grandchild holds FDs
      let drainTimer;
      await Promise.race([
        closeEventPromise,
        new Promise((resolve) => {
          drainTimer = setTimeout(resolve, 500);
          drainTimer.unref?.();
        }),
      ]);
      if (drainTimer) clearTimeout(drainTimer);

      child.stdout?.destroy();
      child.stderr?.destroy();
      process.off('exit', onParentExit);

      return {
        exitCode: exitInfo?.exitCode ?? null,
        signal: exitInfo?.signal ?? null,
        timedOut,
        durationMs: Date.now() - startMs,
        stdout: getStdout(),
        stderr: getStderr(),
      };
    })();
    return stopPromise;
  }

  if (!skipWaitForLive) {
    const deadline = Date.now() + startupTimeoutMs;
    let ready = false;
    let lastErr = null;
    while (Date.now() < deadline) {
      if (exited) {
        process.off('exit', onParentExit);
        const detail = spawnError
          ? `spawn error: ${spawnError.message}`
          : `exitCode=${exitInfo?.exitCode} signal=${exitInfo?.signal}`;
        throw new Error(
          `Agent process exited before ${readyPath} became ready (${detail}).\n--- stdout ---\n${getStdout()}\n--- stderr ---\n${getStderr()}`,
        );
      }
      try {
        const res = await httpRequest(baseUrl, readyPath, {
          method: 'GET',
          timeoutMs: 1000,
        });
        if (res.status === 200) {
          ready = true;
          break;
        }
        lastErr = new Error(`${readyPath} returned HTTP ${res.status}`);
      } catch (err) {
        lastErr = err;
      }
      await delay(30);
    }
    if (!ready) {
      const stopRes = await stop('SIGTERM', 3000);
      throw new Error(
        `Timed out after ${startupTimeoutMs}ms waiting for ${baseUrl}${readyPath} (${lastErr?.message ?? 'unknown'}).\n--- stdout ---\n${stopRes.stdout}\n--- stderr ---\n${stopRes.stderr}`,
      );
    }
  }

  function assertNoSecretsLeaked(secrets) {
    const entries = normalizeSecretEntries(secrets);
    const stdout = getStdout();
    const stderr = getStderr();
    for (const { label, value } of entries) {
      if (stdout.includes(value)) {
        throw new Error(`Secret leak detected: ${label} appeared in agent stdout`);
      }
      if (stderr.includes(value)) {
        throw new Error(`Secret leak detected: ${label} appeared in agent stderr`);
      }
    }
  }

  async function fetchJson(pathname, opts = {}) {
    return httpRequest(baseUrl, pathname, opts);
  }

  async function dispatch(runId, caseId, opts = {}) {
    const headers = { ...(opts.headers || {}) };
    const hasServiceKeyHeader = Object.keys(headers).some(
      (k) => k.toLowerCase() === 'x-core-service-key',
    );
    if (!hasServiceKeyHeader) {
      if (opts.serviceKey !== undefined) {
        if (opts.serviceKey !== null) {
          headers['X-Core-Service-Key'] = opts.serviceKey;
        }
      } else if (env.CORE_TO_AGENT_SHARED_SECRET) {
        headers['X-Core-Service-Key'] = env.CORE_TO_AGENT_SHARED_SECRET;
      }
    }
    const reqOpts = {
      method: opts.method ?? 'POST',
      headers,
      timeoutMs: opts.timeoutMs ?? 15000,
    };
    if (opts.rawBody !== undefined) {
      reqOpts.rawBody = opts.rawBody;
    } else if (opts.body !== undefined) {
      reqOpts.body = opts.body;
    } else {
      reqOpts.body = { runId, caseId };
    }
    return httpRequest(baseUrl, opts.path ?? '/internal/v1/agent-runs', reqOpts);
  }

  return {
    binary,
    pid: child.pid,
    port,
    baseUrl,
    env: { ...env },
    getStdout,
    getStderr,
    getLogs,
    assertNoSecretsLeaked,
    fetchJson,
    dispatch,
    stop,
    get exited() {
      return exited;
    },
    get exitInfo() {
      return exitInfo ? { ...exitInfo } : null;
    },
  };
}
