/**
 * core/fetch-rewrite.js - file:// WebView -> core origin fetch rewrite.
 *
 * The WebView loads from file:///android_asset/web/, so main.js builds its
 * transport from window.location.origin ("file://") and the Connect/grpc-web
 * transport then fetches e.g.
 *   file://exa.language_server_pb.languageserverservice/Method
 * which the WebView rejects: URL scheme "file" is not supported.
 *
 * Rewrite file:// or relative ConnectRPC URLs onto the core origin, preserving
 * method/headers/body and attaching the CSRF token. Idempotent and a no-op for
 * non-RPC / already-absolute http(s) URLs.
 */
var RPC_MARKERS = ['exa.language_server_pb.', 'exa.host_bridge_pb.', '/exa.'];

// RPC path (no leading slash) when `url` is a file:// or relative ConnectRPC
// URL; null for anything else (http(s), blob, data, static assets).
function rpcPathFrom(url) {
  if (!url) return null;
  var s = String(url);
  if (/^(https?|blob|data|wss?|chrome-extension):/i.test(s)) return null;
  var best = -1;
  for (var i = 0; i < RPC_MARKERS.length; i++) {
    var at = s.indexOf(RPC_MARKERS[i]);
    if (at >= 0 && (best === -1 || at < best)) best = at;
  }
  if (best === -1) return null;
  return s.slice(best).replace(/^\/+/, '') || null;
}

function isAbortError(err, signal) {
  if (signal && signal.aborted) return true;
  if (!err) return false;
  if (err.name === 'AbortError') return true;
  if (typeof err.code === 'number' && err.code === 20) return true;
  return false;
}

function isTransientStartupError(err) {
  if (!err) return false;
  var code = String(err.code || (err.cause && err.cause.code) || '').toUpperCase();
  if (code === 'ECONNREFUSED' || code === 'ECONNRESET' || code === 'ENOTFOUND' || code === 'ETIMEDOUT') {
    return true;
  }
  var msg = String(err.message || err || '').toLowerCase();
  if (err.name === 'TypeError') {
    return /failed to fetch|fetch failed|networkerror|network request failed|load failed|connection refused|econnrefused|err_connection_refused/.test(msg);
  }
  return /connection refused|econnrefused|err_connection_refused/.test(msg);
}

function installFetchRewrite() {
  if (global.__AG_FETCH_REWRITE__ || typeof global.fetch !== 'function') return;
  if (global.__APP_CONFIG__ && global.__APP_CONFIG__.isRemoteControl) return;
  var origFetch = global.fetch.bind(global);
  var coreHasResponded = false;
  var startupWindowEnd = Date.now() + 15000;

  function isReplayableBody(body) {
    if (!body) return true;
    if (typeof ReadableStream !== 'undefined' && body instanceof ReadableStream) return false;
    return true;
  }

  function fetchWithStartupRetry(u, opts, retries, attempt) {
    var signal = opts && opts.signal;
    var step = attempt || 0;
    return origFetch(u, opts).then(function (resp) {
      coreHasResponded = true;
      return resp;
    }, function (err) {
      if (retries > 0
          && !coreHasResponded
          && Date.now() < startupWindowEnd
          && !isAbortError(err, signal)
          && isTransientStartupError(err)) {
        return new Promise(function (resolve, reject) {
          var timer = null;
          function onAbort() {
            if (timer !== null) {
              clearTimeout(timer);
              timer = null;
            }
            if (signal && typeof signal.removeEventListener === 'function') {
              signal.removeEventListener('abort', onAbort);
            }
            var abortErr = (signal && signal.reason !== undefined) ? signal.reason : err;
            if (!abortErr || typeof abortErr !== 'object') {
              abortErr = new Error('The operation was aborted.');
              abortErr.name = 'AbortError';
            }
            reject(abortErr);
          }
          if (signal && signal.aborted) {
            onAbort();
            return;
          }
          if (signal && typeof signal.addEventListener === 'function') {
            signal.addEventListener('abort', onAbort, { once: true });
          }
          var backoffMs = Math.min(400, 120 + step * 60);
          timer = setTimeout(function () {
            timer = null;
            if (signal && typeof signal.removeEventListener === 'function') {
              signal.removeEventListener('abort', onAbort);
            }
            if (signal && signal.aborted) {
              onAbort();
              return;
            }
            fetchWithStartupRetry(u, opts, retries - 1, step + 1).then(resolve, reject);
          }, backoffMs);
        });
      }
      throw err;
    });
  }

  function startupRetryBudget(signal, body) {
    if (signal && signal.aborted) return 0;
    if (!isReplayableBody(body)) return 0;
    return (!coreHasResponded && Date.now() < startupWindowEnd) ? 30 : 0;
  }

  function resolveCoreCredentials(targetUrl, init) {
    if (init && init.credentials !== undefined) return init.credentials;
    var sameOriginTarget = false;
    try {
      if (global.location && global.location.origin && global.location.origin !== 'null') {
        sameOriginTarget = new URL(targetUrl).origin === global.location.origin;
      }
    } catch (e) {}
    return sameOriginTarget ? 'same-origin' : 'omit';
  }

  global.fetch = function (resource, init) {
    try {
      // Request object: rebuild against the core origin, keep method/body/signal.
      if (resource && typeof resource === 'object' && typeof resource.url === 'string') {
        var rpath = rpcPathFrom(resource.url);
        if (rpath) {
          try {
            var targetUrl = appendCsrfQuery(coreBase() + '/' + rpath);
            var reqMethod = (init && init.method) || resource.method || 'POST';
            var reqHeaders = new Headers((init && init.headers) || resource.headers || {});
            ensureCsrf(reqHeaders);
            var reqSignal = (init && Object.prototype.hasOwnProperty.call(init, 'signal'))
              ? init.signal
              : resource.signal;

            var bodyPromise;
            if (init && init.body !== undefined) {
              bodyPromise = Promise.resolve(init.body);
            } else {
              try {
                bodyPromise = resource.clone().arrayBuffer().then(function (buf) {
                  return buf.byteLength > 0 ? buf : undefined;
                }).catch(function () { return undefined; });
              } catch (e) {
                bodyPromise = Promise.resolve(undefined);
              }
            }

            return bodyPromise.then(function (bodyData) {
              var nextOpts = {
                method: reqMethod,
                headers: reqHeaders,
                body: bodyData,
                credentials: resolveCoreCredentials(targetUrl, init)
              };
              var passthroughKeys = ['mode', 'cache', 'redirect', 'referrer', 'referrerPolicy', 'keepalive'];
              for (var pk = 0; pk < passthroughKeys.length; pk++) {
                var key = passthroughKeys[pk];
                if (init && Object.prototype.hasOwnProperty.call(init, key)) {
                  nextOpts[key] = init[key];
                } else if (resource[key] !== undefined) {
                  nextOpts[key] = resource[key];
                }
              }
              if (reqSignal) {
                nextOpts.signal = reqSignal;
              }
              return fetchWithStartupRetry(targetUrl, nextOpts, startupRetryBudget(reqSignal, bodyData), 0);
            });
          } catch (e) { warn('fetch rewrite (Request)', e); }
        }
        return origFetch(resource, init);
      }

      // String or URL object: the Connect/grpc-web transport's common path.
      if (typeof resource === 'string' || (typeof URL !== 'undefined' && resource instanceof URL)) {
        var path = rpcPathFrom(String(resource));
        if (path) {
          var url = appendCsrfQuery(coreBase() + '/' + path);
          var headers = new Headers((init && init.headers) || {});
          ensureCsrf(headers);
          var next = {};
          if (init) {
            for (var k in init) {
              if (Object.prototype.hasOwnProperty.call(init, k)) next[k] = init[k];
            }
          }
          next.headers = headers;
          if (next.credentials === undefined) {
            next.credentials = resolveCoreCredentials(url, init);
          }

          return fetchWithStartupRetry(url, next, startupRetryBudget(next.signal, next.body), 0);
        }
      }
    } catch (e) { warn('fetch rewrite', e); }
    return origFetch(resource, init);
  };
  global.__AG_FETCH_REWRITE__ = true;
}

installFetchRewrite();
