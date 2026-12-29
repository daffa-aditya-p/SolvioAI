import { timingSafeEqual } from 'node:crypto';
import http from 'node:http';
import { URL } from 'node:url';
import {
  extractRunIdFromGeminiRequest,
  extractUuidsFromGeminiRequest,
} from './fixtures.mjs';

let globalFcSeq = 0;

function nextFunctionCallId() {
  globalFcSeq += 1;
  return `fc-${globalFcSeq}`;
}

function safeTimingEqual(a, b) {
  if (typeof a !== 'string' || typeof b !== 'string' || b.length === 0) {
    return false;
  }
  const bufA = Buffer.from(a, 'utf8');
  const bufB = Buffer.from(b, 'utf8');
  if (bufA.length !== bufB.length) {
    return false;
  }
  return timingSafeEqual(bufA, bufB);
}

function defaultGrpcStatus(httpStatus) {
  if (httpStatus === 400) return 'INVALID_ARGUMENT';
  if (httpStatus === 401) return 'UNAUTHENTICATED';
  if (httpStatus === 403) return 'PERMISSION_DENIED';
  if (httpStatus === 404) return 'NOT_FOUND';
  if (httpStatus === 409) return 'ABORTED';
  if (httpStatus === 429) return 'RESOURCE_EXHAUSTED';
  if (httpStatus === 503) return 'UNAVAILABLE';
  if (httpStatus === 504) return 'DEADLINE_EXCEEDED';
  return 'INTERNAL';
}

function readRawBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let finished = false;
    req.on('data', (chunk) => chunks.push(chunk));
    req.on('end', () => {
      if (finished) return;
      finished = true;
      resolve(Buffer.concat(chunks).toString('utf8'));
    });
    req.on('error', (err) => {
      if (finished) return;
      finished = true;
      reject(err);
    });
    req.on('aborted', () => {
      if (finished) return;
      finished = true;
      resolve(Buffer.concat(chunks).toString('utf8'));
    });
  });
}

function cloneObj(val) {
  return val === undefined ? undefined : structuredClone(val);
}

function extractFunctionResponses(contents) {
  const results = [];
  if (!Array.isArray(contents)) return results;
  for (const content of contents) {
    if (!Array.isArray(content?.parts)) continue;
    for (const part of content.parts) {
      if (part?.functionResponse && typeof part.functionResponse === 'object') {
        results.push(part.functionResponse);
      }
    }
  }
  return results;
}

function buildUsageMetadata(opts = {}) {
  return (
    opts.usageMetadata ?? {
      promptTokenCount: 120,
      candidatesTokenCount: 32,
      totalTokenCount: 152,
    }
  );
}

export function geminiTextResponse(text, opts = {}) {
  return {
    candidates: [
      {
        content: {
          role: 'model',
          parts: [{ text }],
        },
        finishReason: opts.finishReason ?? 'STOP',
        index: 0,
      },
    ],
    usageMetadata: buildUsageMetadata(opts),
    modelVersion: opts.modelVersion ?? 'gemini-2.5-flash',
  };
}

export function geminiFunctionCallResponse(name, args = {}, opts = {}) {
  const id = opts.id ?? nextFunctionCallId();
  return {
    candidates: [
      {
        content: {
          role: 'model',
          parts: [
            {
              functionCall: {
                id,
                name,
                args,
              },
            },
          ],
        },
        finishReason: opts.finishReason ?? 'STOP',
        index: 0,
      },
    ],
    usageMetadata: buildUsageMetadata(opts),
    modelVersion: opts.modelVersion ?? 'gemini-2.5-flash',
  };
}

export function geminiMultiFunctionCallResponse(calls, opts = {}) {
  const parts = calls.map((call) => ({
    functionCall: {
      id: call.id ?? nextFunctionCallId(),
      name: call.name,
      args: call.args ?? {},
    },
  }));
  return {
    candidates: [
      {
        content: {
          role: 'model',
          parts,
        },
        finishReason: opts.finishReason ?? 'STOP',
        index: 0,
      },
    ],
    usageMetadata: buildUsageMetadata(opts),
    modelVersion: opts.modelVersion ?? 'gemini-2.5-flash',
  };
}

export function geminiErrorResponse(status, message, grpcStatus) {
  return {
    error: {
      code: status,
      message,
      status: grpcStatus ?? defaultGrpcStatus(status),
    },
  };
}

function isStepWrapper(value) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false;
  return (
    'response' in value ||
    'errorStatus' in value ||
    'rawBody' in value ||
    'dropConnection' in value ||
    'delayMs' in value
  );
}

export function createMockGemini(options = {}) {
  const expectedApiKey =
    options.expectedApiKey ?? options.geminiApiKey ?? '';

  const requests = [];
  const violations = [];
  const faults = [];
  const routes = new Map(); // key -> { handler, queue, turnIndex }
  const defaultQueue = [];
  let defaultHandler = null;
  let defaultTurnIndex = 0;
  let callSeq = 0;
  const activeTimers = new Set();
  let server = null;
  let baseUrl = '';

  function recordViolation(kind, requestIndex, detail) {
    violations.push({
      kind,
      requestIndex,
      detail,
      timestamp: new Date().toISOString(),
    });
  }

  function sleepWithAbort(ms, req, res) {
    if (!ms || ms <= 0) {
      return Promise.resolve(true);
    }
    return new Promise((resolve) => {
      let settled = false;
      const done = (ok) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        activeTimers.delete(timer);
        req.off('close', onClose);
        res.off('close', onClose);
        resolve(ok);
      };
      const onClose = () => {
        if (!res.writableEnded) {
          done(false);
        }
      };
      const timer = setTimeout(() => done(true), ms);
      activeTimers.add(timer);
      req.once('close', onClose);
      res.once('close', onClose);
    });
  }

  function sendJson(res, status, obj, extraHeaders = {}) {
    const raw = JSON.stringify(obj);
    res.writeHead(status, {
      'Content-Type': 'application/json; charset=utf-8',
      'Content-Length': Buffer.byteLength(raw, 'utf8'),
      ...extraHeaders,
    });
    res.end(raw);
    return { status, rawBody: raw, body: obj };
  }

  function sendRaw(res, status, raw, contentType = 'application/json; charset=utf-8', extraHeaders = {}) {
    res.writeHead(status, {
      'Content-Type': contentType,
      'Content-Length': Buffer.byteLength(raw, 'utf8'),
      ...extraHeaders,
    });
    res.end(raw);
    return { status, rawBody: raw, body: null };
  }

  function matchRouteKey(body) {
    if (routes.size === 0) return null;
    const primaryRunId = extractRunIdFromGeminiRequest(body);
    const uuids = extractUuidsFromGeminiRequest(body);
    const uuidsLower = new Set(uuids.map((u) => u.toLowerCase()));

    // 1. Prefer exact match on extracted labeled runId
    if (primaryRunId) {
      for (const key of routes.keys()) {
        if (key.toLowerCase() === primaryRunId.toLowerCase()) {
          return key;
        }
      }
    }

    // 2. Match any extracted UUID in contents against route keys
    for (const key of routes.keys()) {
      if (uuidsLower.has(key.toLowerCase())) {
        return key;
      }
    }

    // 3. Fallback substring match on serialized contents (for custom non-UUID route keys)
    const contentsStr = JSON.stringify(body?.contents ?? []).toLowerCase();
    for (const key of routes.keys()) {
      if (contentsStr.includes(key.toLowerCase())) {
        return key;
      }
    }

    return null;
  }

  function findFault(ctx) {
    for (const rule of faults) {
      if (rule.remaining <= 0) continue;
      if (typeof rule.match === 'function' && !rule.match(ctx)) {
        continue;
      }
      rule.remaining -= 1;
      return rule;
    }
    return null;
  }

  function buildContext(reqRecord, body, model, routeKey, turnIndex) {
    const contents = Array.isArray(body?.contents) ? body.contents : [];
    const fnResponses = extractFunctionResponses(contents);
    const lastFunctionResponse =
      fnResponses.length > 0 ? fnResponses[fnResponses.length - 1] : null;
    const toolDeclarations = Array.isArray(body?.tools?.[0]?.functionDeclarations)
      ? body.tools[0].functionDeclarations
      : [];

    return {
      callIndex: reqRecord.index,
      turnIndex,
      req: reqRecord,
      body,
      contents,
      model,
      routeKey,
      lastFunctionResponse,
      toolDeclarations,
      extractLastToolResult(name) {
        for (let i = fnResponses.length - 1; i >= 0; i -= 1) {
          if (!name || fnResponses[i].name === name) {
            return fnResponses[i].response ?? null;
          }
        }
        return null;
      },
    };
  }

  async function executeStep(step, ctx, req, res) {
    const resolved = typeof step === 'function' ? await step(ctx) : step;
    if (!isStepWrapper(resolved)) {
      return sendJson(res, 200, resolved);
    }

    if (resolved.delayMs && resolved.delayMs > 0) {
      const stillOpen = await sleepWithAbort(resolved.delayMs, req, res);
      if (!stillOpen) {
        return { status: 0, rawBody: '', body: null, aborted: true };
      }
    }
    if (resolved.dropConnection) {
      req.socket?.destroy();
      return { status: 0, rawBody: '', body: null, dropped: true };
    }
    const headers = resolved.headers && typeof resolved.headers === 'object' ? resolved.headers : {};
    if (typeof resolved.rawBody === 'string') {
      return sendRaw(
        res,
        resolved.status ?? 200,
        resolved.rawBody,
        resolved.contentType ?? 'application/json; charset=utf-8',
        headers,
      );
    }
    if (resolved.errorStatus) {
      return sendJson(
        res,
        resolved.errorStatus,
        geminiErrorResponse(
          resolved.errorStatus,
          resolved.message ?? `Injected Gemini error (${resolved.errorStatus})`,
          resolved.grpcStatus,
        ),
        headers,
      );
    }
    const status = resolved.status ?? 200;
    const payload =
      typeof resolved.response === 'function'
        ? await resolved.response(ctx)
        : resolved.response;
    return sendJson(res, status, payload, headers);
  }

  async function handleRequest(req, res) {
    const startMs = Date.now();
    const url = new URL(req.url || '/', 'http://127.0.0.1');
    const pathname = url.pathname;
    const method = (req.method || 'GET').toUpperCase();
    const rawBody = await readRawBody(req);
    let parsedBody = null;
    if (rawBody.trim().length > 0) {
      try {
        parsedBody = JSON.parse(rawBody);
      } catch {
        parsedBody = null;
      }
    }

    const reqIndex = callSeq++;
    const reqFlags = {
      queryKeyLeak: false,
      doubledPrefix: false,
      streamingEndpoint: false,
      invalidAuthHeader: false,
      unexpectedEndpoint: false,
    };

    const reqRecord = {
      index: reqIndex,
      timestamp: new Date().toISOString(),
      method,
      path: pathname,
      rawUrl: req.url || '/',
      query: Object.fromEntries(url.searchParams.entries()),
      headers: { ...req.headers },
      rawBody,
      body: parsedBody,
      model: null,
      matchedKey: null,
      matchedUuids: extractUuidsFromGeminiRequest(parsedBody),
      flags: reqFlags,
      responseStatus: 0,
      responseBody: null,
      durationMs: 0,
    };
    requests.push(reqRecord);

    const finalize = (result) => {
      reqRecord.responseStatus = result?.status ?? 0;
      reqRecord.responseBody =
        result?.body !== null && result?.body !== undefined
          ? cloneObj(result.body)
          : result?.rawBody ?? null;
      reqRecord.durationMs = Date.now() - startMs;
    };

    // Flag query parameter ?key= leakage
    if (url.searchParams.has('key')) {
      reqFlags.queryKeyLeak = true;
      recordViolation(
        'QUERY_KEY_LEAK',
        reqIndex,
        `API key leaked in query string on ${pathname}`,
      );
    }

    // Detect doubled /v1beta/v1beta/ path
    if (/^\/v1beta\/v1beta\//i.test(pathname)) {
      reqFlags.doubledPrefix = true;
      recordViolation(
        'DOUBLED_V1BETA_PREFIX',
        reqIndex,
        `Doubled /v1beta/ prefix detected: ${pathname}`,
      );
      const out = sendJson(
        res,
        404,
        geminiErrorResponse(404, `Invalid doubled /v1beta path: ${pathname}`, 'NOT_FOUND'),
      );
      finalize(out);
      return;
    }

    // Detect :streamGenerateContent (KITO must use StreamingModeNone unary :generateContent)
    if (pathname.match(/^\/v1beta\/models\/([A-Za-z0-9._-]+):streamGenerateContent$/)) {
      reqFlags.streamingEndpoint = true;
      recordViolation(
        'UNEXPECTED_STREAMING_ENDPOINT',
        reqIndex,
        `Unexpected streaming endpoint hit: ${pathname}`,
      );
      const out = sendJson(
        res,
        400,
        geminiErrorResponse(
          400,
          'Streaming endpoint is not allowed; use unary :generateContent (StreamingModeNone)',
          'INVALID_ARGUMENT',
        ),
      );
      finalize(out);
      return;
    }

    const genMatch = pathname.match(
      /^\/v1beta\/models\/([A-Za-z0-9._-]+):generateContent$/,
    );
    if (method !== 'POST' || !genMatch) {
      reqFlags.unexpectedEndpoint = true;
      recordViolation(
        'UNEXPECTED_ENDPOINT',
        reqIndex,
        `Unexpected endpoint hit: ${method} ${pathname}`,
      );
      const out = sendJson(
        res,
        404,
        geminiErrorResponse(404, `Unknown Gemini endpoint: ${method} ${pathname}`, 'NOT_FOUND'),
      );
      finalize(out);
      return;
    }

    reqRecord.model = genMatch[1];

    // Auth check: strictly x-goog-api-key header (and reject ?key= leakage even if header matches)
    if (reqFlags.queryKeyLeak) {
      const out = sendJson(
        res,
        401,
        geminiErrorResponse(
          401,
          'API key must be passed via x-goog-api-key header, not query string',
          'UNAUTHENTICATED',
        ),
      );
      finalize(out);
      return;
    }

    if (expectedApiKey) {
      const providedKey = req.headers['x-goog-api-key'];
      if (typeof providedKey !== 'string' || !safeTimingEqual(providedKey, expectedApiKey)) {
        reqFlags.invalidAuthHeader = true;
        recordViolation(
          'INVALID_API_KEY_HEADER',
          reqIndex,
          'Missing or mismatched x-goog-api-key header',
        );
        const out = sendJson(
          res,
          401,
          geminiErrorResponse(401, 'Invalid x-goog-api-key header', 'UNAUTHENTICATED'),
        );
        finalize(out);
        return;
      }
    }

    // Priority 1: per-key route responder (match runId / caseId in contents)
    const matchedKey = matchRouteKey(parsedBody);
    reqRecord.matchedKey = matchedKey;

    if (matchedKey !== null) {
      const route = routes.get(matchedKey);
      const turnIdx = route.turnIndex;
      const ctx = buildContext(reqRecord, parsedBody, genMatch[1], matchedKey, turnIdx);

      // Priority 2 check: fault matching this specific route request (if injected)
      const fault = findFault(ctx);
      if (fault) {
        try {
          const out = await executeStep(
            {
              delayMs: fault.delayMs,
              dropConnection: fault.dropConnection,
              rawBody: fault.rawBody,
              status: fault.status,
              contentType: fault.contentType,
              headers: fault.headers,
              errorStatus: fault.rawBody === undefined && !fault.dropConnection ? fault.status ?? 500 : undefined,
              grpcStatus: fault.grpcStatus,
              message: fault.message,
            },
            ctx,
            req,
            res,
          );
          finalize(out);
        } catch (err) {
          if (!res.writableEnded) {
            const out = sendJson(
              res,
              500,
              geminiErrorResponse(500, err instanceof Error ? err.message : String(err), 'INTERNAL'),
            );
            finalize(out);
          } else {
            finalize({ status: res.statusCode, rawBody: '', body: null });
          }
        }
        return;
      }

      route.turnIndex += 1;
      let step;
      if (route.queue && route.queue.length > 0) {
        step = route.queue.shift();
      } else if (route.handler) {
        step = route.handler;
      } else {
        const out = sendJson(
          res,
          500,
          geminiErrorResponse(
            500,
            `MockGemini route "${matchedKey}" exhausted its scripted queue at turn ${turnIdx}`,
            'INTERNAL',
          ),
        );
        finalize(out);
        return;
      }

      try {
        const out = await executeStep(step, ctx, req, res);
        finalize(out);
      } catch (err) {
        if (!res.writableEnded) {
          const out = sendJson(
            res,
            500,
            geminiErrorResponse(500, err instanceof Error ? err.message : String(err), 'INTERNAL'),
          );
          finalize(out);
        } else {
          finalize({ status: res.statusCode, rawBody: '', body: null });
        }
      }
      return;
    }

    // Build context for default path (faults -> defaultQueue -> defaultHandler)
    const ctx = buildContext(reqRecord, parsedBody, genMatch[1], null, defaultTurnIndex);

    // Priority 2: fault rules
    const fault = findFault(ctx);
    if (fault) {
      try {
        const out = await executeStep(
          {
            delayMs: fault.delayMs,
            dropConnection: fault.dropConnection,
            rawBody: fault.rawBody,
            status: fault.status,
            contentType: fault.contentType,
            headers: fault.headers,
            errorStatus: fault.rawBody === undefined && !fault.dropConnection ? fault.status ?? 500 : undefined,
            grpcStatus: fault.grpcStatus,
            message: fault.message,
          },
          ctx,
          req,
          res,
        );
        finalize(out);
      } catch (err) {
        if (!res.writableEnded) {
          const out = sendJson(
            res,
            500,
            geminiErrorResponse(500, err instanceof Error ? err.message : String(err), 'INTERNAL'),
          );
          finalize(out);
        } else {
          finalize({ status: res.statusCode, rawBody: '', body: null });
        }
      }
      return;
    }

    // Priority 3: default FIFO queue or fallback handler
    defaultTurnIndex += 1;
    let step;
    if (defaultQueue.length > 0) {
      step = defaultQueue.shift();
    } else if (defaultHandler) {
      step = defaultHandler;
    } else {
      const out = sendJson(
        res,
        500,
        geminiErrorResponse(
          500,
          'MockGemini has no matching route, queued response, or default handler',
          'INTERNAL',
        ),
      );
      finalize(out);
      return;
    }

    try {
      const out = await executeStep(step, ctx, req, res);
      finalize(out);
    } catch (err) {
      if (!res.writableEnded) {
        const out = sendJson(
          res,
          500,
          geminiErrorResponse(500, err instanceof Error ? err.message : String(err), 'INTERNAL'),
        );
        finalize(out);
      } else {
        finalize({ status: res.statusCode, rawBody: '', body: null });
      }
    }
  }

  const api = {
    get url() {
      return baseUrl;
    },

    get port() {
      return server?.address()?.port ?? 0;
    },

    async start() {
      if (server) return api;
      server = http.createServer((req, res) => {
        handleRequest(req, res).catch(() => {
          if (!res.headersSent) {
            res.writeHead(500, { 'Content-Type': 'application/json' });
          }
          if (!res.writableEnded) {
            res.end(JSON.stringify(geminiErrorResponse(500, 'Unhandled mock error', 'INTERNAL')));
          }
        });
      });
      await new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(0, '127.0.0.1', resolve);
      });
      const addr = server.address();
      baseUrl = `http://127.0.0.1:${addr.port}`;
      return api;
    },

    async close() {
      for (const timer of activeTimers) {
        clearTimeout(timer);
      }
      activeTimers.clear();
      if (!server) return;
      const s = server;
      server = null;
      baseUrl = '';
      s.closeAllConnections?.();
      await new Promise((resolve) => s.close(() => resolve()));
    },

    setRoute(key, handlerOrQueue) {
      if (Array.isArray(handlerOrQueue)) {
        routes.set(key, {
          queue: [...handlerOrQueue],
          handler: null,
          turnIndex: 0,
        });
      } else if (typeof handlerOrQueue === 'function') {
        routes.set(key, {
          queue: [],
          handler: handlerOrQueue,
          turnIndex: 0,
        });
      } else {
        routes.set(key, {
          queue: [handlerOrQueue],
          handler: null,
          turnIndex: 0,
        });
      }
    },

    deleteRoute(key) {
      routes.delete(key);
    },

    enqueue(...responsesOrFns) {
      defaultQueue.push(...responsesOrFns);
    },

    setDefaultHandler(fn) {
      defaultHandler = fn;
    },

    injectFault(rule) {
      faults.push({
        remaining: rule.times ?? 1,
        status: rule.status,
        grpcStatus: rule.grpcStatus,
        message: rule.message,
        delayMs: rule.delayMs ?? 0,
        rawBody: rule.rawBody,
        contentType: rule.contentType,
        headers: rule.headers,
        dropConnection: Boolean(rule.dropConnection),
        match: rule.match,
      });
    },

    getRequests() {
      return cloneObj(requests);
    },

    getRequestsForKey(key) {
      const lower = key.toLowerCase();
      return cloneObj(
        requests.filter(
          (r) =>
            (r.matchedKey && r.matchedKey.toLowerCase() === lower) ||
            r.matchedUuids.some((u) => u.toLowerCase() === lower) ||
            JSON.stringify(r.body?.contents ?? []).toLowerCase().includes(lower),
        ),
      );
    },

    getViolations() {
      return cloneObj(violations);
    },

    getToolDeclarations(reqOrBody) {
      const body = reqOrBody?.body && typeof reqOrBody.body === 'object' ? reqOrBody.body : reqOrBody;
      const decls = body?.tools?.[0]?.functionDeclarations;
      return Array.isArray(decls) ? cloneObj(decls) : [];
    },

    /**
     * Scans ALL received systemInstruction, contents, URLs, and headers for forbidden substrings
     * (e.g. customer PII, JWTs, secrets). Returns an array of matches (empty array = clean).
     */
    checkNoForbiddenStrings(forbiddenList = []) {
      const needles = forbiddenList.filter((s) => typeof s === 'string' && s.length > 0);
      const hits = [];
      for (const req of requests) {
        const targets = [
          { location: 'url', text: req.rawUrl || '' },
          { location: 'headers', text: JSON.stringify(req.headers || {}) },
          {
            location: 'systemInstruction',
            text:
              req.body?.systemInstruction !== undefined
                ? JSON.stringify(req.body.systemInstruction)
                : '',
          },
          {
            location: 'contents',
            text:
              req.body?.contents !== undefined
                ? JSON.stringify(req.body.contents)
                : '',
          },
        ];
        for (const target of targets) {
          const hayLower = target.text.toLowerCase();
          for (const needle of needles) {
            if (hayLower.includes(needle.toLowerCase())) {
              hits.push({
                requestIndex: req.index,
                location: target.location,
                matched: needle,
              });
            }
          }
        }
      }
      return hits;
    },

    reset() {
      requests.length = 0;
      violations.length = 0;
      faults.length = 0;
      routes.clear();
      defaultQueue.length = 0;
      defaultHandler = null;
      defaultTurnIndex = 0;
    },
  };

  return api;
}
