function createAsyncEventQueue() {
  var items = [];
  var waiters = [];
  var closed = false;
  var closeError = null;

  return {
    push: function (item) {
      if (closed) return;
      if (waiters.length > 0) {
        var w = waiters.shift();
        w.resolve({ value: item, done: false });
      } else {
        items.push(item);
      }
    },
    close: function (err) {
      if (closed) return;
      closed = true;
      closeError = err || null;
      while (waiters.length > 0) {
        var w = waiters.shift();
        if (closeError) {
          w.reject(closeError);
        } else {
          w.resolve({ value: undefined, done: true });
        }
      }
    },
    iterator: (function () {
      var gen = {};
      gen.next = function () {
        if (items.length > 0) {
          return Promise.resolve({ value: items.shift(), done: false });
        }
        if (closed) {
          if (closeError) {
            return Promise.reject(closeError);
          }
          return Promise.resolve({ value: undefined, done: true });
        }
        return new Promise(function (resolve, reject) {
          waiters.push({ resolve: resolve, reject: reject });
        });
      };
      gen.return = function () {
        closed = true;
        items.length = 0;
        return Promise.resolve({ value: undefined, done: true });
      };
      if (typeof Symbol !== "undefined" && Symbol.asyncIterator) {
        gen[Symbol.asyncIterator] = function () {
          return gen;
        };
      }
      return gen;
    })()
  };
}

function makeVoiceError(rawMsg) {
  var msg = String(rawMsg || "Voice recognition failed");
  var err = new Error(msg);
  var lower = msg.toLowerCase();
  if (/permission.*denied|not\s+granted|record_audio|not\s+allowed|notallowederror|permissiondeniederror|securityerror/.test(lower)) {
    err.name = "NotAllowedError";
  } else if (/no\s+microphone|device\s+not\s+found|notfounderror|overconstrainederror|no_device/.test(lower)) {
    err.name = "NotFoundError";
  }
  return err;
}

function resolveVoiceLang(req) {
  if (req && req.languageCodesExplicit && Array.isArray(req.languageCodes) && req.languageCodes.length > 0) {
    var first = String(req.languageCodes[0] || "").trim();
    if (first) return first;
  }
  return "auto";
}

function ensureSessionReady(session) {
  if (!session || session.readySent) return;
  session.readySent = true;
  session.queue.push({
    message: {
      case: "ready",
      value: { sessionId: session.id }
    }
  });
}

function transcribeViaNativeBridge(base64Audio, mimeType) {
  return new Promise(function (resolve, reject) {
    var a = getAndroid();
    if (!a || typeof a.transcribeAudio !== "function") {
      reject(new Error("Native audio transcription bridge not available"));
      return;
    }
    setTimeout(function () {
      try {
        var raw = a.transcribeAudio(getBridgeToken(), base64Audio, mimeType || "audio/wav");
        var res = JSON.parse(raw || "{}");
        if (res && res.ok) {
          resolve(String(res.text || "").trim());
        } else {
          reject(makeVoiceError((res && res.error) || "Failed to transcribe audio"));
        }
      } catch (err) {
        reject(err);
      }
    }, 10);
  });
}

function startWebAudioMediaRecorderFallback(session) {
  ensureSessionReady(session);
  if (!navigator.mediaDevices || typeof navigator.mediaDevices.getUserMedia !== "function") {
    hideVoiceHud();
    session.queue.close(makeVoiceError("Microphone is not available in this WebView"));
    activeSessions.delete(session.id);
    return;
  }
  navigator.mediaDevices.getUserMedia({ audio: true }).then(function (stream) {
    if (session.aborted || session.stopped) {
      hideVoiceHud();
      stream.getTracks().forEach(function (t) { t.stop(); });
      return;
    }
    session.mediaStream = stream;
    session.recorderChunks = [];
    var recorder = new MediaRecorder(stream);
    session.mediaRecorder = recorder;
    recorder.ondataavailable = function (e) {
      if (e.data && e.data.size > 0) {
        session.recorderChunks.push(e.data);
      }
    };
    recorder.onstop = function () {
      stream.getTracks().forEach(function (t) { t.stop(); });
      if (session.aborted) {
        hideVoiceHud();
        session.queue.close();
        activeSessions.delete(session.id);
        return;
      }
      var mime = recorder.mimeType || "audio/webm";
      var blob = new Blob(session.recorderChunks, { type: mime });
      blobToBase64(blob).then(function (b64) {
        return transcribeViaNativeBridge(b64, mime);
      }).then(function (text) {
        hideVoiceHud();
        if (text) {
          session.queue.push({
            message: {
              case: "transcription",
              value: { text: text, isFinal: true }
            }
          });
        }
        session.queue.push({
          message: { case: "complete", value: {} }
        });
        session.queue.close();
        activeSessions.delete(session.id);
      }).catch(function (err) {
        hideVoiceHud();
        session.queue.close(err instanceof Error ? err : makeVoiceError(err));
        activeSessions.delete(session.id);
      });
    };
    recorder.start();
  }).catch(function (err) {
    hideVoiceHud();
    session.queue.close(err instanceof Error ? err : makeVoiceError(err));
    activeSessions.delete(session.id);
  });
}

var voiceHudEl = null;
var voiceHudTextEl = null;

function ensureVoiceHud() {
  if (voiceHudEl) return voiceHudEl;
  if (!document.body) return null;

  if (!document.getElementById("agy-voice-hud-styles")) {
    var st = document.createElement("style");
    st.id = "agy-voice-hud-styles";
    st.textContent = [
      ".agy-voice-hud {",
      "  position: fixed; left: 50%; bottom: 72px; transform: translateX(-50%); z-index: 99995;",
      "  max-width: min(92vw, 440px); min-width: 190px; padding: 7px 12px;",
      "  border-radius: 999px; background: var(--card, #191919); color: var(--foreground, #cccccc);",
      "  border: 1px solid rgba(0, 122, 204, 0.45);",
      "  border: 1px solid color-mix(in srgb, var(--primary, #007acc) 45%, transparent);",
      "  box-shadow: 0 10px 26px rgba(0, 0, 0, 0.36);",
      "  backdrop-filter: blur(8px); -webkit-backdrop-filter: blur(8px);",
      "  display: none; align-items: center; gap: 8px; font-size: var(--text-sm, 12px); font-weight: 500;",
      "  font-family: inherit;",
      "}",
      ".agy-voice-hud.active { display: inline-flex; }",
      ".agy-voice-pulse {",
      "  width: 8px; height: 8px; border-radius: 50%; background: var(--error, #ef4444); flex-shrink: 0;",
      "  box-shadow: 0 0 0 0 rgba(239, 68, 68, 0.7);",
      "  box-shadow: 0 0 0 0 color-mix(in srgb, var(--error, #ef4444) 70%, transparent);",
      "  animation: agyVoicePulse 1.25s infinite;",
      "}",
      "@keyframes agyVoicePulse {",
      "  0% { box-shadow: 0 0 0 0 rgba(239, 68, 68, 0.7); box-shadow: 0 0 0 0 color-mix(in srgb, var(--error, #ef4444) 70%, transparent); }",
      "  70% { box-shadow: 0 0 0 7px transparent; }",
      "  100% { box-shadow: 0 0 0 0 transparent; }",
      "}",
      ".agy-voice-hud-text {",
      "  flex: 1; min-width: 0; display: -webkit-box; -webkit-box-orient: vertical;",
      "  -webkit-line-clamp: 2; overflow: hidden; overflow-wrap: anywhere;",
      "}"
    ].join("\n");
    (document.head || document.documentElement).appendChild(st);
  }

  var hud = document.createElement("div");
  hud.className = "agy-voice-hud";
  var dot = document.createElement("span");
  dot.className = "agy-voice-pulse";
  var txt = document.createElement("span");
  txt.className = "agy-voice-hud-text";
  txt.textContent = "Listening...";
  hud.appendChild(dot);
  hud.appendChild(txt);
  document.body.appendChild(hud);
  voiceHudEl = hud;
  voiceHudTextEl = txt;
  return hud;
}

function showVoiceHud(text) {
  try {
    var hud = ensureVoiceHud();
    if (!hud) return;
    if (voiceHudTextEl) {
      voiceHudTextEl.textContent = text || "Listening...";
    }
    hud.classList.add("active");
  } catch (_) {}
}

function hideVoiceHud() {
  try {
    if (voiceHudEl) {
      voiceHudEl.classList.remove("active");
    }
  } catch (_) {}
}

window.__onAgVoiceEvent = function (ev) {
  if (!ev || !ev.sessionId) return;
  var session = activeSessions.get(ev.sessionId);
  if (!session) return;

  if (ev.type === "ready") {
    showVoiceHud("Listening... speak now");
    ensureSessionReady(session);
    return;
  }

  if (ev.type === "partial") {
    var partialText = String(ev.text || "");
    session.lastText = partialText;
    if (partialText) {
      showVoiceHud("🎙️ " + partialText);
    }
    session.queue.push({
      message: {
        case: "transcription",
        value: { text: partialText, isFinal: false }
      }
    });
    if (session.onSpeechRecognitionResult) {
      session.onSpeechRecognitionResult(partialText, false);
    }
    return;
  }

  if (ev.type === "final_segment") {
    var segText = String(ev.text || "").trim();
    if (segText) {
      showVoiceHud("✓ " + segText);
      session.queue.push({
        message: {
          case: "transcription",
          value: { text: segText, isFinal: true }
        }
      });
      if (session.onSpeechRecognitionResult) {
        session.onSpeechRecognitionResult(segText, true);
      }
    }
    return;
  }

  if (ev.type === "final") {
    var finalText = String(ev.text || "").trim();
    session.finalSent = true;
    if (finalText) {
      session.lastText = finalText;
      showVoiceHud("✓ " + finalText);
      session.queue.push({
        message: {
          case: "transcription",
          value: { text: finalText, isFinal: true }
        }
      });
      if (session.onSpeechRecognitionResult) {
        session.onSpeechRecognitionResult(finalText, true);
      }
    }
    return;
  }

  if (ev.type === "complete") {
    hideVoiceHud();
    if (!session.continuous && !session.finalSent && session.lastText && session.lastText.trim()) {
      session.finalSent = true;
      session.queue.push({
        message: {
          case: "transcription",
          value: { text: session.lastText.trim(), isFinal: true }
        }
      });
    }
    session.queue.push({
      message: {
        case: "complete",
        value: {}
      }
    });
    session.queue.close();
    if (session.onSpeechRecognitionEnd) {
      session.onSpeechRecognitionEnd();
    }
    activeSessions.delete(session.id);
    return;
  }

  if (ev.type === "fallback_webaudio") {
    showVoiceHud("Recording audio (Cloud STT)...");
    session.usingWebAudioFallback = true;
    startWebAudioMediaRecorderFallback(session);
    return;
  }

  if (ev.type === "error") {
    hideVoiceHud();
    var errMsg = ev.error || "Voice recognition failed";
    if (session.onSpeechRecognitionError) {
      session.onSpeechRecognitionError(errMsg);
    }
    session.queue.close(makeVoiceError(errMsg));
    activeSessions.delete(session.id);
  }
};

function streamAudioTranscription(req, opts, fallbackFn) {
  var a = getAndroid();
  if (!a || typeof a.startVoiceRecognition !== "function") {
    if (typeof fallbackFn === "function") {
      return fallbackFn();
    }
  }

  var sessionId = "ag-voice-" + (++sessionCounter) + "-" + Date.now();
  var queue = createAsyncEventQueue();
  var continuous = !!(req && req.continuous);
  var session = {
    id: sessionId,
    continuous: continuous,
    queue: queue,
    readySent: false,
    finalSent: false,
    lastText: "",
    pcmChunks: [],
    aborted: false,
    stopped: false,
    usingWebAudioFallback: !shouldUseNativeMic(),
    mediaRecorder: null,
    mediaStream: null,
    recorderChunks: []
  };
  activeSessions.set(sessionId, session);

  if (opts && opts.signal) {
    var handleAbort = function () {
      hideVoiceHud();
      session.aborted = true;
      activeSessions.delete(sessionId);
      if (session.mediaRecorder && session.mediaRecorder.state !== "inactive") {
        try { session.mediaRecorder.stop(); } catch (_) {}
      }
      if (session.mediaStream) {
        try {
          session.mediaStream.getTracks().forEach(function (t) { t.stop(); });
        } catch (_) {}
      }
      try {
        if (a && typeof a.cancelVoiceRecognition === "function") {
          a.cancelVoiceRecognition(getBridgeToken(), sessionId);
        }
      } catch (_) {}
      queue.close();
    };
    if (opts.signal.aborted) {
      handleAbort();
      return queue.iterator;
    }
    opts.signal.addEventListener("abort", handleAbort, { once: true });
  }

  if (shouldUseNativeMic()) {
    try {
      var voiceLang = resolveVoiceLang(req);
      var started = a.startVoiceRecognition(getBridgeToken(), sessionId, continuous, voiceLang);
      if (!started) {
        session.usingWebAudioFallback = true;
        startWebAudioMediaRecorderFallback(session);
      }
    } catch (err) {
      session.usingWebAudioFallback = true;
      startWebAudioMediaRecorderFallback(session);
    }
  } else {
    ensureSessionReady(session);
  }

  return queue.iterator;
}

function sendAudioChunk(req, fallbackFn) {
  var sid = req && req.sessionId;
  var session = sid ? activeSessions.get(sid) : null;
  if (!session) {
    if (typeof fallbackFn === "function") {
      return fallbackFn();
    }
    return Promise.resolve({});
  }
  if (req && req.data) {
    var bytes = req.data instanceof Uint8Array ? req.data : new Uint8Array(req.data);
    if (bytes.byteLength > 0) {
      session.pcmChunks.push(bytes);
    }
  }
  return Promise.resolve({});
}

function endAudioSession(req, fallbackFn) {
  var sid = req && req.sessionId;
  var session = sid ? activeSessions.get(sid) : null;
  if (!session) {
    if (activeSessions.size === 0) {
      hideVoiceHud();
    }
    if (typeof fallbackFn === "function") {
      return fallbackFn();
    }
    return Promise.resolve({});
  }
  session.stopped = true;

  if (session.mediaRecorder && session.mediaRecorder.state !== "inactive") {
    showVoiceHud("Processing voice transcription...");
    try {
      session.mediaRecorder.stop();
    } catch (_) {
      hideVoiceHud();
    }
    return Promise.resolve({});
  }

  if (session.usingWebAudioFallback && session.pcmChunks.length > 0) {
    showVoiceHud("Processing voice transcription...");
    var wavB64 = pcmChunksToWavBase64(session.pcmChunks, 16000);
    session.pcmChunks = [];
    if (!wavB64) {
      hideVoiceHud();
      session.queue.push({ message: { case: "complete", value: {} } });
      session.queue.close();
      activeSessions.delete(session.id);
      return Promise.resolve({});
    }
    return transcribeViaNativeBridge(wavB64, "audio/wav").then(function (text) {
      hideVoiceHud();
      if (text) {
        session.queue.push({
          message: {
            case: "transcription",
            value: { text: text, isFinal: true }
          }
        });
      }
      session.queue.push({ message: { case: "complete", value: {} } });
      session.queue.close();
      activeSessions.delete(session.id);
      return {};
    }).catch(function (err) {
      hideVoiceHud();
      session.queue.close(err);
      activeSessions.delete(session.id);
      throw err;
    });
  }

  var a = getAndroid();
  if (a && typeof a.stopVoiceRecognition === "function") {
    try {
      a.stopVoiceRecognition(getBridgeToken(), session.id);
    } catch (_) {
      hideVoiceHud();
      session.queue.push({ message: { case: "complete", value: {} } });
      session.queue.close();
      activeSessions.delete(session.id);
    }
  } else {
    hideVoiceHud();
    session.queue.push({ message: { case: "complete", value: {} } });
    session.queue.close();
    activeSessions.delete(session.id);
  }
  return Promise.resolve({});
}
