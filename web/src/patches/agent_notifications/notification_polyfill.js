/**
 * patches/agent_notifications/notification_polyfill.js - W3C Notification API
 * polyfill backed by AndroidBridge (AgentNotificationManager). Installed only
 * when window.Android exposes showAgentNotification so desktop browsers and
 * Remote Desktop WebViews degrade gracefully without clobbering native APIs.
 */

function resolveNativePermission() {
  var bridge = getNativeBridge();
  if (!bridge) {
    return 'denied';
  }
  try {
    if (typeof bridge.hasNotificationPermission === 'function') {
      if (bridge.hasNotificationPermission(getBridgeToken())) {
        state.permissionDeniedThisSession = false;
        return 'granted';
      }
      if (state.permissionDeniedThisSession) {
        return 'denied';
      }
      if (typeof bridge.requestNotificationPermission === 'function') {
        return 'default';
      }
      return 'denied';
    }
  } catch (_) {
    return 'denied';
  }
  return 'granted';
}

function resolvePendingPermissionRequests(result) {
  var resolvers = state.permissionResolvers.splice(0, state.permissionResolvers.length);
  for (var i = 0; i < resolvers.length; i++) {
    try {
      resolvers[i](result);
    } catch (_) {}
  }
}

function handleNativePermissionResult(granted) {
  var ok = !!granted;
  state.permissionDeniedThisSession = !ok;
  resolvePendingPermissionRequests(ok ? 'granted' : 'denied');
}

var MAX_ACTIVE_NOTIFICATIONS = 64;

function enforceActiveNotificationCap() {
  while (state.activeByTag.size > MAX_ACTIVE_NOTIFICATIONS) {
    var oldestEntry = state.activeByTag.entries().next();
    if (!oldestEntry || oldestEntry.done) {
      break;
    }
    var oldestTag = oldestEntry.value[0];
    var oldestNotif = oldestEntry.value[1];
    state.activeByTag.delete(oldestTag);
    if (oldestNotif) {
      untrackTagForCascade(oldestNotif._cascadeId, oldestTag);
    }
  }
}

function trackTagForCascade(cascadeId, tag) {
  if (!cascadeId || !tag) {
    return;
  }
  var set = state.tagsByCascadeId.get(cascadeId);
  if (!set) {
    set = new Set();
    state.tagsByCascadeId.set(cascadeId, set);
  }
  set.add(tag);
}

function untrackTagForCascade(cascadeId, tag) {
  if (!cascadeId || !tag) {
    return;
  }
  var set = state.tagsByCascadeId.get(cascadeId);
  if (set) {
    set.delete(tag);
    if (set.size === 0) {
      state.tagsByCascadeId.delete(cascadeId);
    }
  }
}

function createNotificationPolyfill() {
  function AgNotification(title, options) {
    if (!(this instanceof AgNotification)) {
      throw new TypeError("Failed to construct 'Notification': Please use the 'new' operator.");
    }
    var opts = (options && typeof options === 'object') ? options : {};
    var resolvedTitle = (title === undefined || title === null) ? '' : String(title);
    var resolvedBody = (opts.body === undefined || opts.body === null) ? '' : String(opts.body);
    var resolvedTag = (typeof opts.tag === 'string' && opts.tag.trim())
      ? opts.tag.trim()
      : ('agy-notif-' + (++state.tagSeq));
    var resolvedSilent = !!opts.silent;
    var resolvedCascadeId = extractCascadeId(resolvedTag, opts);

    this.title = resolvedTitle;
    this.body = resolvedBody;
    this.tag = resolvedTag;
    this.silent = resolvedSilent;
    this.data = opts.data !== undefined ? opts.data : null;
    this.icon = typeof opts.icon === 'string' ? opts.icon : '';
    this.dir = typeof opts.dir === 'string' ? opts.dir : 'auto';
    this.lang = typeof opts.lang === 'string' ? opts.lang : '';
    this.onclick = null;
    this.onclose = null;
    this.onerror = null;
    this.onshow = null;

    this._cascadeId = resolvedCascadeId;
    this._closed = false;
    this._listeners = Object.create(null);

    if (isAgentFinishedNotification(resolvedTag, resolvedBody) && isHostForeground()) {
      this._closed = true;
      return;
    }

    // Replace any existing JS entry with the same tag without cancelling the newly posted Android alert
    var prev = state.activeByTag.get(resolvedTag);
    if (prev && prev !== this) {
      prev._detachWithoutCancel();
    }
    state.activeByTag.set(resolvedTag, this);
    if (resolvedCascadeId) {
      trackTagForCascade(resolvedCascadeId, resolvedTag);
    }

    var posted = false;
    var bridge = getNativeBridge();
    if (bridge) {
      try {
        posted = !!bridge.showAgentNotification(
          getBridgeToken(),
          resolvedTag,
          resolvedTitle,
          resolvedBody,
          resolvedSilent,
          resolvedCascadeId
        );
      } catch (_) {
        posted = false;
      }
    }

    if (!posted) {
      if (state.activeByTag.get(resolvedTag) === this) {
        state.activeByTag.delete(resolvedTag);
      }
      untrackTagForCascade(resolvedCascadeId, resolvedTag);
    } else {
      enforceActiveNotificationCap();
    }

    var self = this;
    Promise.resolve().then(function () {
      if (!self._closed) {
        self._emit(posted ? 'show' : 'error');
      }
    });
  }

  AgNotification.prototype.addEventListener = function (type, listener) {
    if (typeof type !== 'string' || typeof listener !== 'function') {
      return;
    }
    var list = this._listeners[type];
    if (!list) {
      list = [];
      this._listeners[type] = list;
    }
    if (list.indexOf(listener) === -1) {
      list.push(listener);
    }
  };

  AgNotification.prototype.removeEventListener = function (type, listener) {
    if (typeof type !== 'string' || typeof listener !== 'function') {
      return;
    }
    var list = this._listeners[type];
    if (!list) {
      return;
    }
    var idx = list.indexOf(listener);
    if (idx !== -1) {
      list.splice(idx, 1);
    }
  };

  AgNotification.prototype.dispatchEvent = function (event) {
    if (!event || typeof event.type !== 'string') {
      return false;
    }
    this._emit(event.type, event);
    return true;
  };

  AgNotification.prototype._hasListeners = function (type) {
    var list = this._listeners[type];
    return !!(list && list.length > 0);
  };

  AgNotification.prototype._emit = function (type, eventObj) {
    var ev = eventObj || { type: type, target: this, currentTarget: this };
    var handler = this['on' + type];
    if (typeof handler === 'function') {
      try {
        handler.call(this, ev);
      } catch (_) {}
    }
    var list = this._listeners[type];
    if (list && list.length > 0) {
      var copy = list.slice();
      for (var i = 0; i < copy.length; i++) {
        try {
          copy[i].call(this, ev);
        } catch (_) {}
      }
    }
  };

  AgNotification.prototype._detachWithoutCancel = function () {
    if (this._closed) {
      return;
    }
    this._closed = true;
    if (state.activeByTag.get(this.tag) === this) {
      state.activeByTag.delete(this.tag);
    }
    untrackTagForCascade(this._cascadeId, this.tag);
    this._emit('close');
  };

  AgNotification.prototype._triggerClick = function () {
    this._emit('click');
  };

  AgNotification.prototype.close = function () {
    if (this._closed) {
      return;
    }
    this._closed = true;
    if (state.activeByTag.get(this.tag) === this) {
      state.activeByTag.delete(this.tag);
    }
    untrackTagForCascade(this._cascadeId, this.tag);
    var bridge = getNativeBridge();
    if (bridge && typeof bridge.cancelAgentNotification === 'function') {
      try {
        bridge.cancelAgentNotification(getBridgeToken(), this.tag);
      } catch (_) {}
    }
    this._emit('close');
  };

  Object.defineProperty(AgNotification, 'permission', {
    get: resolveNativePermission,
    enumerable: true,
    configurable: true
  });

  AgNotification.requestPermission = function (callback) {
    var finalize = function (res) {
      if (typeof callback === 'function') {
        try {
          callback(res);
        } catch (_) {}
      }
      return res;
    };

    var current = resolveNativePermission();
    if (current === 'granted') {
      return Promise.resolve(finalize('granted'));
    }

    var bridge = getNativeBridge();
    if (!bridge || typeof bridge.requestNotificationPermission !== 'function') {
      state.permissionDeniedThisSession = true;
      return Promise.resolve(finalize('denied'));
    }

    return new Promise(function (resolve) {
      var settled = false;
      var timer = null;
      var done = function (res) {
        if (settled) {
          return;
        }
        settled = true;
        if (timer !== null && typeof clearTimeout === 'function') {
          clearTimeout(timer);
          timer = null;
        }
        resolve(finalize(res));
      };

      var alreadyInFlight = state.permissionResolvers.length > 0;
      state.permissionResolvers.push(done);

      if (typeof setTimeout === 'function') {
        timer = setTimeout(function () {
          var idx = state.permissionResolvers.indexOf(done);
          if (idx !== -1) {
            state.permissionResolvers.splice(idx, 1);
          }
          done(resolveNativePermission() === 'granted' ? 'granted' : 'denied');
        }, PERMISSION_TIMEOUT_MS);
      }

      if (alreadyInFlight) {
        return;
      }

      var launched = false;
      try {
        launched = !!bridge.requestNotificationPermission(getBridgeToken());
      } catch (_) {
        launched = false;
      }

      if (!launched) {
        var nowGranted = false;
        try {
          nowGranted = typeof bridge.hasNotificationPermission === 'function'
            && !!bridge.hasNotificationPermission(getBridgeToken());
        } catch (_) {}
        state.permissionDeniedThisSession = !nowGranted;
        resolvePendingPermissionRequests(nowGranted ? 'granted' : 'denied');
        return;
      }
    });
  };

  return AgNotification;
}

function installNotificationPolyfill() {
  if (!hasNativeBridge() || state.installedNotificationPolyfill) {
    return false;
  }
  try {
    var AgNotification = createNotificationPolyfill();
    Object.defineProperty(window, 'Notification', {
      value: AgNotification,
      writable: true,
      configurable: true,
      enumerable: false
    });
    state.installedNotificationPolyfill = true;
    return true;
  } catch (_) {
    try {
      window.Notification = createNotificationPolyfill();
      state.installedNotificationPolyfill = true;
      return true;
    } catch (_2) {
      return false;
    }
  }
}
