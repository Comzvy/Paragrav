package com.paragrav.gateway.handlers

import android.content.Context
import android.util.Log
import com.paragrav.core.CoreServerService
import com.paragrav.core.WakeLockHolder
import org.json.JSONObject

/**
 * Manages tagged adaptive WakeLock/WifiLock leases for long-running autonomous tasks.
 *
 * All lease state is delegated cleanly to [WakeLockHolder] under a single monitor
 * lock so concurrent acquire/release/status/cleanup calls cannot race or leak orphaned
 * hardware locks.
 */
class PowerHandler {

    private val appContext: Context?
    private val explicitHolder: WakeLockHolder?
    private var fallbackHolder: WakeLockHolder? = null
    private val activeTags = LinkedHashSet<String>()

    constructor(context: Context?) {
        this.appContext = context?.applicationContext ?: context
        this.explicitHolder = null
    }

    /** Constructor for deterministic pure-JVM unit tests without an Android Context. */
    constructor(wakeLockHolder: WakeLockHolder?) {
        this.appContext = null
        this.explicitHolder = wakeLockHolder
    }

    @Synchronized
    fun handle(payload: JSONObject?): JSONObject {
        val resp = JSONObject()
        try {
            val req = payload ?: JSONObject()
            val action = if (req.isNull("action")) {
                "acquire"
            } else {
                req.optString("action", "acquire").trim()
            }
            if (!"acquire".equals(action, ignoreCase = true) &&
                !"release".equals(action, ignoreCase = true) &&
                !"status".equals(action, ignoreCase = true)
            ) {
                return errorResponse(400, "invalid action: $action")
            }

            val rawTag = if (req.isNull("tag")) {
                "agy_task"
            } else {
                req.optString("tag", "agy_task")
            }
            var tag = rawTag.trim()
            if (tag.isEmpty()) {
                tag = "agy_task"
            }
            if (tag.length > MAX_TAG_LENGTH) {
                return errorResponse(400, "tag exceeds max length of $MAX_TAG_LENGTH")
            }

            val holder = resolveHolderLocked()
                ?: return errorResponse(503, "WakeLockHolder unavailable")

            cleanupUnheldLocked(holder)

            val leaseTag = leaseKey(tag)
            if ("release".equals(action, ignoreCase = true)) {
                activeTags.remove(tag)
                holder.releaseLease(leaseTag)
                logDebug("Released wakelock lease: $tag")
                resp.put("ok", true)
                resp.put("held", false)
                resp.put("tag", tag)
                return resp
            }

            if ("status".equals(action, ignoreCase = true)) {
                val held = holder.hasLease(leaseTag)
                if (!held) {
                    activeTags.remove(tag)
                }
                resp.put("ok", true)
                resp.put("held", held)
                resp.put("tag", tag)
                return resp
            }

            if (!activeTags.contains(tag) && activeTags.size >= MAX_ACTIVE_TAGS) {
                return errorResponse(400, "max active wakelock tags ($MAX_ACTIVE_TAGS) reached")
            }

            val rawTimeoutMs = req.optLong("timeout_ms", 0L)
            val effectiveTimeoutMs = WakeLockHolder.clampTimeout(rawTimeoutMs)

            holder.pulseLease(leaseTag, effectiveTimeoutMs)
            val held = holder.hasLease(leaseTag)
            if (held) {
                activeTags.add(tag)
            } else {
                activeTags.remove(tag)
            }
            logDebug("Acquired wakelock lease: $tag timeout=${effectiveTimeoutMs}ms")

            resp.put("ok", true)
            resp.put("held", held)
            resp.put("tag", tag)
            resp.put("timeout_ms", effectiveTimeoutMs)
        } catch (e: Exception) {
            logWarn("wakelock error: ${e.message}")
            try {
                resp.put("ok", false)
                resp.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return resp
    }

    @Synchronized
    fun cleanupUnheld() {
        val holder = resolveHolderLocked()
        if (holder != null) {
            cleanupUnheldLocked(holder)
        } else {
            activeTags.clear()
        }
    }

    private fun cleanupUnheldLocked(holder: WakeLockHolder) {
        val it = activeTags.iterator()
        while (it.hasNext()) {
            val tag = it.next()
            if (!holder.hasLease(leaseKey(tag))) {
                it.remove()
            }
        }
    }

    @Synchronized
    fun releaseAll() {
        val holder = resolveHolderLocked()
        if (holder != null) {
            for (tag in ArrayList(activeTags)) {
                try {
                    holder.releaseLease(leaseKey(tag))
                } catch (_: Exception) {
                }
            }
        }
        activeTags.clear()
        fallbackHolder?.shutdown()
        fallbackHolder = null
    }

    @Synchronized
    fun getActiveTagCount(): Int {
        val holder = resolveHolderLocked()
        if (holder != null) {
            cleanupUnheldLocked(holder)
        }
        return activeTags.size
    }

    private fun resolveHolderLocked(): WakeLockHolder? {
        if (explicitHolder != null) {
            return explicitHolder
        }
        val serviceHolder = CoreServerService.getWakeLockHolder()
        if (serviceHolder != null) {
            fallbackHolder?.shutdown()
            fallbackHolder = null
            return serviceHolder
        }
        var fb = fallbackHolder
        if (fb == null) {
            fb = WakeLockHolder()
            val ctx = appContext
            if (ctx != null) {
                fb.bind(ctx)
            }
            fallbackHolder = fb
        }
        return fb
    }

    companion object {
        private const val TAG = "PowerHandler"
        const val MAX_ACTIVE_TAGS = 64
        const val MAX_TAG_LENGTH = 64

        private fun leaseKey(tag: String): String = "${WakeLockHolder.LEASE_DAEMON_TASK}:$tag"

        private fun errorResponse(status: Int, error: String): JSONObject {
            val resp = JSONObject()
            try {
                resp.put("ok", false)
                resp.put("status", status)
                resp.put("error", error)
            } catch (_: Exception) {
            }
            return resp
        }

        private fun logDebug(msg: String) {
            try {
                Log.d(TAG, msg)
            } catch (_: Throwable) {
            }
        }

        private fun logWarn(msg: String) {
            try {
                Log.w(TAG, msg)
            } catch (_: Throwable) {
            }
        }
    }
}
