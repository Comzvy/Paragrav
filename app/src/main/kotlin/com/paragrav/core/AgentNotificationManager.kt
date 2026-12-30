package com.paragrav.core

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.provider.Settings
import android.util.Log
import com.paragrav.BuildConfig
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.ArrayDeque
import java.util.Locale

/**
 * Posts, updates, and cancels native Android desktop-style notifications when an
 * AI agent finishes a task or requests user action.
 *
 * Uses dedicated channels ([CHANNEL_ID] for audible heads-up alerts and
 * [SILENT_CHANNEL_ID] when in-app chimes or Voice Mode suppress OS audio),
 * distinct from the silent persistent [ForegroundNotification.CHANNEL_ID].
 * Notification IDs are deterministically hashed per tag into a reserved range
 * (`300000..399999`) under the `"agy_agent:"` tag namespace so multiple
 * conversations stack cleanly without colliding with foreground or gateway
 * notifications, and tapping any notification routes directly back to its
 * conversation in [com.paragrav.ui.MainActivity].
 */
object AgentNotificationManager {

    private const val TAG = "AgentNotification"

    const val CHANNEL_ID = "agent_alerts_channel"
    const val SILENT_CHANNEL_ID = "agent_alerts_silent_channel"
    internal const val CHANNEL_IMPORTANCE = NotificationManager.IMPORTANCE_HIGH
    internal const val SILENT_CHANNEL_IMPORTANCE = NotificationManager.IMPORTANCE_DEFAULT
    internal const val LOCKSCREEN_VISIBILITY = Notification.VISIBILITY_PRIVATE

    const val NOTIFICATION_TAG_PREFIX = "agy_agent:"
    const val NOTIFICATION_ID_BASE = 300000
    const val NOTIFICATION_ID_SPAN = 100000

    const val PERMISSION_POST_NOTIFICATIONS = "android.permission.POST_NOTIFICATIONS"

    @JvmField
    val ACTION_OPEN_AGENT_NOTIFICATION: String =
        "${BuildConfig.APPLICATION_ID}.action.OPEN_AGENT_NOTIFICATION"

    const val EXTRA_AGENT_CASCADE_ID = "com.paragrav.extra.AGENT_CASCADE_ID"
    const val EXTRA_AGENT_NOTIFICATION_TAG = "com.paragrav.extra.AGENT_NOTIFICATION_TAG"
    const val EXTRA_AGENT_NOTIFICATION_AUTH_TOKEN = "com.paragrav.extra.AGENT_NOTIFICATION_AUTH_TOKEN"

    internal const val TAP_URI_SCHEME = "agy-notif"
    @JvmField
    internal val TAP_TARGET_ACTIVITY: Class<*> = AgentNotificationTrampolineActivity::class.java

    internal const val RATE_LIMIT_MAX_PER_WINDOW = 12
    internal const val RATE_LIMIT_WINDOW_MS = 10_000L
    internal const val PER_TAG_COOLDOWN_MS = 1_500L
    internal const val MAX_ACTIVE_NOTIFICATIONS = 24
    private const val MAX_TRACKED_TAGS = 256

    const val MAX_TITLE_CHARS = 120
    const val MAX_BODY_CHARS = 500
    const val MAX_TAG_CHARS = 160
    const val MAX_CASCADE_ID_CHARS = 128

    private const val DEFAULT_TITLE = "Paragrav"
    private const val DEFAULT_TAG = "agent"

    private val NOTIFICATION_INTENT_TOKEN: String = createNotificationIntentToken()
    private val RATE_LIMIT_LOCK = Any()
    private val RECENT_POST_TIMES_MS = ArrayDeque<Long>()
    private val LAST_POST_BY_TAG_MS = HashMap<String, Long>()

    @Volatile
    private var cachedSmallIcon: Int = 0

    /** Strategy for requesting notification permission given runtime SDK and targetSdkVersion. */
    enum class PermissionRequestStrategy {
        ALREADY_GRANTED,
        RUNTIME_PROMPT,
        OPEN_APP_SETTINGS,
        UNAVAILABLE
    }

    /** Lightweight record for pure-JVM active notification eviction tests. */
    internal class ActiveEntry(
        @JvmField val androidTag: String,
        @JvmField val id: Int,
        @JvmField val postTimeMs: Long
    )

    /** Immutable normalized payload produced by pure-JVM sanitization for posting and unit tests. */
    internal class Payload(
        @JvmField val tag: String,
        @JvmField val androidTag: String,
        @JvmField val notificationId: Int,
        @JvmField val title: String,
        @JvmField val body: String,
        @JvmField val silent: Boolean,
        @JvmField val cascadeId: String,
        @JvmField val channelId: String
    )

    /**
     * Returns `true` when notifications are enabled for the app and, on
     * Android 13+ (API 33+), `POST_NOTIFICATIONS` is granted.
     * Never throws [SecurityException].
     */
    @JvmStatic
    fun hasNotificationPermission(context: Context?): Boolean {
        if (context == null) return false
        return try {
            val appCtx = context.applicationContext ?: context
            val manager = appCtx.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
                ?: return false
            val notificationsEnabled = manager.areNotificationsEnabled()
            var postNotifGranted = true
            if (Build.VERSION.SDK_INT >= 33 /* Android 13 / TIRAMISU */) {
                val granted = appCtx.checkSelfPermission(PERMISSION_POST_NOTIFICATIONS)
                postNotifGranted = granted == PackageManager.PERMISSION_GRANTED
            }
            resolveEffectivePermissionGranted(
                notificationsEnabled, Build.VERSION.SDK_INT, postNotifGranted
            )
        } catch (t: Throwable) {
            safeLogWarn("hasNotificationPermission check failed: ${t.message}")
            false
        }
    }

    /**
     * Pure-JVM permission evaluation: `areNotificationsEnabled == false` ALWAYS
     * returns `false` and is never overridden by `POST_NOTIFICATIONS` grant state.
     */
    @JvmStatic
    fun resolveEffectivePermissionGranted(
        areNotificationsEnabled: Boolean,
        sdkInt: Int,
        postNotificationsGranted: Boolean
    ): Boolean {
        if (!areNotificationsEnabled) return false
        if (sdkInt >= 33 /* Android 13 / TIRAMISU */) {
            return postNotificationsGranted
        }
        return true
    }

    /**
     * Determines how to request notification permission. On API 33+ with
     * `targetSdkVersion < 33` (e.g. targetSdk 28 for W^X), programmatic
     * `requestPermissions(POST_NOTIFICATIONS)` is silently auto-denied by Android,
     * so we direct the user to App Notification Settings after ensuring channels exist.
     */
    @JvmStatic
    fun resolvePermissionRequestStrategy(
        sdkInt: Int,
        targetSdkVersion: Int,
        currentlyGranted: Boolean
    ): PermissionRequestStrategy {
        if (currentlyGranted) return PermissionRequestStrategy.ALREADY_GRANTED
        if (sdkInt >= 33 /* Android 13 / TIRAMISU */) {
            return if (targetSdkVersion >= 33) {
                PermissionRequestStrategy.RUNTIME_PROMPT
            } else {
                PermissionRequestStrategy.OPEN_APP_SETTINGS
            }
        }
        if (sdkInt >= Build.VERSION_CODES.O) {
            return PermissionRequestStrategy.OPEN_APP_SETTINGS
        }
        return PermissionRequestStrategy.UNAVAILABLE
    }

    @JvmStatic
    fun resolveTargetSdkVersion(context: Context?): Int {
        if (context == null) return 28
        try {
            val appCtx = context.applicationContext ?: context
            val info = appCtx.applicationInfo
            if (info != null && info.targetSdkVersion > 0) {
                return info.targetSdkVersion
            }
        } catch (_: Throwable) {
        }
        return 28
    }

    @JvmStatic
    fun buildAppNotificationSettingsIntent(context: Context?): Intent {
        val pkg = context?.packageName ?: BuildConfig.APPLICATION_ID
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val intent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
            intent.putExtra(Settings.EXTRA_APP_PACKAGE, pkg)
            return intent
        }
        return buildAppDetailsSettingsIntent(context)
    }

    @JvmStatic
    fun buildAppDetailsSettingsIntent(context: Context?): Intent {
        val pkg = context?.packageName ?: BuildConfig.APPLICATION_ID
        val intent = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS)
        intent.data = Uri.fromParts("package", pkg, null)
        return intent
    }

    /** Per-process 256-bit random token used by [AgentNotificationTrampolineActivity]. */
    @JvmStatic
    fun getNotificationIntentToken(): String = NOTIFICATION_INTENT_TOKEN

    /** Constant-time verification of the per-process notification trampoline token. */
    @JvmStatic
    fun matchesNotificationIntentToken(candidate: String?): Boolean =
        matchesTokenConstantTime(NOTIFICATION_INTENT_TOKEN, candidate)

    @JvmStatic
    internal fun matchesTokenConstantTime(expected: String?, candidate: String?): Boolean {
        if (expected.isNullOrEmpty() || candidate.isNullOrEmpty()) return false
        return try {
            MessageDigest.isEqual(
                expected.toByteArray(StandardCharsets.UTF_8),
                candidate.toByteArray(StandardCharsets.UTF_8)
            )
        } catch (_: Throwable) {
            false
        }
    }

    /**
     * Pure-JVM gate verifying that an incoming notification click intent carries our
     * constant-time per-process trampoline token before MainActivity acts on it.
     */
    @JvmStatic
    fun isVerifiedNotificationIntent(
        authToken: String?,
        action: String?,
        rawTag: String?,
        rawCascadeId: String?
    ): Boolean {
        val hasNotificationPayload = ACTION_OPEN_AGENT_NOTIFICATION == action
            || (!rawCascadeId.isNullOrBlank())
            || (!rawTag.isNullOrBlank())
        if (!hasNotificationPayload) return false
        return matchesNotificationIntentToken(authToken)
    }

    /**
     * Returns `true` when `tag` or `body` represents an "Agent finished" completion
     * notification (distinct from action-required / permission prompts or
     * persistent foreground service notifications).
     */
    @JvmStatic
    fun isAgentFinishedNotification(tag: String?, body: String?): Boolean {
        val cleanTag = tag?.trim()?.lowercase(Locale.US) ?: ""
        if (cleanTag == "agent-finished" ||
            cleanTag.startsWith("agent-finished-") ||
            cleanTag.startsWith("${NOTIFICATION_TAG_PREFIX}agent-finished-")
        ) {
            return true
        }
        val cleanBody = body?.trim()?.lowercase(Locale.US) ?: ""
        return cleanBody == "agent finished" || cleanBody.startsWith("agent finished:")
    }

    /**
     * Pure-JVM policy gate: "Agent finished" notifications must ONLY appear when
     * the app is genuinely in the background — suppress them whenever the app
     * workspace is open and active on screen.
     */
    @JvmStatic
    fun shouldSuppressNotification(
        tag: String?,
        body: String?,
        isHostForeground: Boolean,
    ): Boolean = isHostForeground && isAgentFinishedNotification(tag, body)

    /**
     * Posts a native Android notification for an agent event (completion or
     * action required). Returns `true` if the notification was submitted.
     */
    @JvmStatic
    fun show(
        context: Context?,
        tag: String?,
        title: String?,
        body: String?,
        silent: Boolean,
        cascadeId: String?
    ): Boolean {
        if (context == null) return false
        val appCtx = context.applicationContext ?: context
        if (!hasNotificationPermission(appCtx)) return false
        return try {
            val manager = appCtx.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
                ?: return false
            ensureChannels(manager)
            val payload = buildPayload(tag, title, body, silent, cascadeId)
            if (!tryAcquirePostSlot(payload.tag, monotonicNowMs())) {
                safeLogWarn("Rate-limited agent notification for tag=${payload.tag}")
                return false
            }
            enforceActiveNotificationCap(manager, payload)
            val notification = buildNotification(appCtx, payload)
            manager.notify(payload.androidTag, payload.notificationId, notification)
            true
        } catch (se: SecurityException) {
            safeLogWarn("Notification permission rejected by system: ${se.message}")
            false
        } catch (t: Throwable) {
            safeLogWarn("Failed to post agent notification: ${t.message}")
            false
        }
    }

    /** Cancels a specific agent notification previously posted with `tag`. */
    @JvmStatic
    fun cancel(context: Context?, tag: String?) {
        if (context == null || tag == null) return
        val safeTag = sanitizeTagOrEmpty(tag)
        if (safeTag.isEmpty()) return
        try {
            val appCtx = context.applicationContext ?: context
            val manager = appCtx.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
            manager?.cancel(buildAndroidTag(safeTag), stableNotificationId(safeTag))
        } catch (t: Throwable) {
            Log.w(TAG, "Failed to cancel agent notification: ${t.message}")
        }
    }

    /**
     * Cancels all active agent notifications associated with `cascadeId`,
     * including any posted before a WebView reload.
     */
    @JvmStatic
    fun cancelByCascadeId(context: Context?, cascadeId: String?) {
        if (context == null || cascadeId == null) return
        val safeCascadeId = sanitizeCascadeId(cascadeId)
        if (safeCascadeId.isEmpty()) return
        try {
            val appCtx = context.applicationContext ?: context
            val manager = appCtx.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
                ?: return
            // Cancel direct fallback tag if posted with tag == cascadeId
            manager.cancel(buildAndroidTag(safeCascadeId), stableNotificationId(safeCascadeId))

            val active = manager.activeNotifications ?: return
            for (sbn in active) {
                if (sbn == null || !isAgentNotificationTag(sbn.tag)) continue
                val extraCascadeId = sbn.notification?.extras?.getString(EXTRA_AGENT_CASCADE_ID)
                if (safeCascadeId == extraCascadeId) {
                    manager.cancel(sbn.tag, sbn.id)
                }
            }
        } catch (t: Throwable) {
            Log.w(TAG, "Failed to cancel notifications for conversation: ${t.message}")
        }
    }

    /** Ensures channels exist given a Context (safe no-op if context or manager is null). */
    @JvmStatic
    fun ensureChannelsForContext(context: Context?) {
        if (context == null) return
        try {
            val appCtx = context.applicationContext ?: context
            val manager = appCtx.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
            ensureChannels(manager)
        } catch (t: Throwable) {
            safeLogWarn("ensureChannelsForContext failed: ${t.message}")
        }
    }

    /** Ensures both audible and silent agent notification channels exist on API 26+. */
    @JvmStatic
    fun ensureChannels(manager: NotificationManager?) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && manager != null) {
            val alerts = NotificationChannel(CHANNEL_ID, "Paragrav Agent Alerts", CHANNEL_IMPORTANCE)
            alerts.description = "Alerts when an AI agent finishes a task or needs your attention"
            alerts.enableVibration(true)
            alerts.enableLights(true)
            alerts.setShowBadge(true)
            alerts.lockscreenVisibility = LOCKSCREEN_VISIBILITY
            manager.createNotificationChannel(alerts)

            val silent = NotificationChannel(
                SILENT_CHANNEL_ID, "Paragrav Agent Alerts (Silent)", SILENT_CHANNEL_IMPORTANCE
            )
            silent.description = "Silent agent alerts while in-app sounds or Voice Mode are active"
            silent.setSound(null, null)
            silent.enableVibration(false)
            silent.enableLights(false)
            silent.setShowBadge(true)
            silent.lockscreenVisibility = LOCKSCREEN_VISIBILITY
            manager.createNotificationChannel(silent)
        }
    }

    @JvmStatic
    internal fun tryAcquirePostSlot(safeTag: String?, nowMs: Long): Boolean {
        val key = if (safeTag.isNullOrEmpty()) DEFAULT_TAG else safeTag
        synchronized(RATE_LIMIT_LOCK) {
            val cutoff = nowMs - RATE_LIMIT_WINDOW_MS
            while (RECENT_POST_TIMES_MS.isNotEmpty()) {
                val oldest = RECENT_POST_TIMES_MS.peekFirst()
                if (oldest != null && (oldest <= cutoff || oldest > nowMs)) {
                    RECENT_POST_TIMES_MS.pollFirst()
                } else {
                    break
                }
            }
            val lastTagPost = LAST_POST_BY_TAG_MS[key]
            if (lastTagPost != null && nowMs >= lastTagPost
                && (nowMs - lastTagPost) < PER_TAG_COOLDOWN_MS
            ) {
                return false
            }
            if (RECENT_POST_TIMES_MS.size >= RATE_LIMIT_MAX_PER_WINDOW) {
                return false
            }
            RECENT_POST_TIMES_MS.addLast(nowMs)
            LAST_POST_BY_TAG_MS[key] = nowMs
            if (LAST_POST_BY_TAG_MS.size > MAX_TRACKED_TAGS) {
                val it = LAST_POST_BY_TAG_MS.entries.iterator()
                while (it.hasNext()) {
                    val e = it.next()
                    if (key != e.key && (nowMs < e.value || (nowMs - e.value) >= PER_TAG_COOLDOWN_MS)) {
                        it.remove()
                    }
                }
            }
            return true
        }
    }

    @JvmStatic
    internal fun resetRateLimiterForTests() {
        synchronized(RATE_LIMIT_LOCK) {
            RECENT_POST_TIMES_MS.clear()
            LAST_POST_BY_TAG_MS.clear()
        }
    }

    @JvmStatic
    internal fun selectEvictionsForCap(
        activeAgentNotifs: List<ActiveEntry>?,
        incomingAndroidTag: String?,
        incomingId: Int,
        maxActive: Int
    ): List<ActiveEntry> {
        if (activeAgentNotifs.isNullOrEmpty() || maxActive <= 0) {
            return emptyList()
        }
        val others = ArrayList<ActiveEntry>(activeAgentNotifs.size)
        for (entry in activeAgentNotifs) {
            if (!isAgentNotificationTag(entry.androidTag)) continue
            if (entry.id == incomingId && entry.androidTag == incomingAndroidTag) continue
            others.add(entry)
        }
        if (others.size < maxActive) {
            return emptyList()
        }
        others.sortWith(Comparator { a, b -> java.lang.Long.compare(a.postTimeMs, b.postTimeMs) })
        val evictCount = others.size - maxActive + 1
        return ArrayList(others.subList(0, evictCount))
    }

    private fun enforceActiveNotificationCap(manager: NotificationManager?, incoming: Payload?) {
        if (manager == null || incoming == null) return
        try {
            val active = manager.activeNotifications
            if (active == null || active.isEmpty()) return
            val entries = ArrayList<ActiveEntry>(active.size)
            for (sbn in active) {
                if (sbn != null && isAgentNotificationTag(sbn.tag)) {
                    entries.add(ActiveEntry(sbn.tag, sbn.id, sbn.postTime))
                }
            }
            val toEvict = selectEvictionsForCap(
                entries, incoming.androidTag, incoming.notificationId, MAX_ACTIVE_NOTIFICATIONS
            )
            for (evict in toEvict) {
                manager.cancel(evict.androidTag, evict.id)
            }
        } catch (t: Throwable) {
            safeLogWarn("Failed enforcing active notification cap: ${t.message}")
        }
    }

    @JvmStatic
    internal fun buildTapUriString(safeTag: String?): String {
        val key = if (safeTag.isNullOrEmpty()) DEFAULT_TAG else safeTag
        return "$TAP_URI_SCHEME:$key"
    }

    private fun monotonicNowMs(): Long {
        return try {
            SystemClock.elapsedRealtime()
        } catch (_: Throwable) {
            System.currentTimeMillis()
        }
    }

    private fun createNotificationIntentToken(): String {
        val random = ByteArray(32)
        SecureRandom().nextBytes(random)
        val hex = "0123456789abcdef".toCharArray()
        val encoded = CharArray(random.size * 2)
        for (i in random.indices) {
            val value = random[i].toInt() and 0xFF
            encoded[i * 2] = hex[value ushr 4]
            encoded[i * 2 + 1] = hex[value and 0x0F]
        }
        return String(encoded)
    }

    private fun safeLogWarn(message: String) {
        try {
            Log.w(TAG, message)
        } catch (_: Throwable) {
            // Pure-JVM unit tests use android.jar stubs
        }
    }

    internal fun resolveSmallIcon(appCtx: Context): Int {
        var icon = cachedSmallIcon
        if (icon != 0) return icon
        val res = appCtx.resources
        val pkg = appCtx.packageName
        // Resolve monochrome Paragrav status bar VectorDrawable
        icon = res.getIdentifier("ic_stat_paragrav", "drawable", pkg)
        if (icon == 0) {
            icon = res.getIdentifier("ic_notification", "drawable", pkg)
        }
        if (icon == 0) {
            icon = android.R.drawable.stat_notify_chat
        } else {
            cachedSmallIcon = icon
        }
        return icon
    }

    @Suppress("DEPRECATION")
    private fun buildNotification(appCtx: Context, payload: Payload): Notification {
        val icon = resolveSmallIcon(appCtx)

        val tapIntent = Intent(appCtx, AgentNotificationTrampolineActivity::class.java)
        tapIntent.action = ACTION_OPEN_AGENT_NOTIFICATION
        tapIntent.data = Uri.fromParts(TAP_URI_SCHEME, payload.tag, null)
        tapIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        tapIntent.putExtra(EXTRA_AGENT_NOTIFICATION_TAG, payload.tag)
        if (payload.cascadeId.isNotEmpty()) {
            tapIntent.putExtra(EXTRA_AGENT_CASCADE_ID, payload.cascadeId)
        }

        val contentIntent = PendingIntent.getActivity(
            appCtx,
            payload.notificationId,
            tapIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(appCtx, payload.channelId)
        } else {
            Notification.Builder(appCtx)
        }

        builder.setContentTitle(payload.title)
            .setSmallIcon(icon)
            .setContentIntent(contentIntent)
            .setAutoCancel(true)
            .setShowWhen(true)
            .setWhen(System.currentTimeMillis())
            .setCategory(Notification.CATEGORY_STATUS)
            .setVisibility(LOCKSCREEN_VISIBILITY)

        if (payload.body.isNotEmpty()) {
            builder.setContentText(payload.body)
            builder.setStyle(Notification.BigTextStyle().bigText(payload.body))
        }

        val extras = Bundle()
        extras.putString(EXTRA_AGENT_NOTIFICATION_TAG, payload.tag)
        if (payload.cascadeId.isNotEmpty()) {
            extras.putString(EXTRA_AGENT_CASCADE_ID, payload.cascadeId)
        }
        builder.addExtras(extras)

        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            if (payload.silent) {
                builder.setPriority(Notification.PRIORITY_DEFAULT)
                builder.setDefaults(0)
                builder.setSound(null)
            } else {
                builder.setPriority(Notification.PRIORITY_HIGH)
                builder.setDefaults(Notification.DEFAULT_ALL)
            }
        }

        return builder.build()
    }

    /** Pure-JVM payload builder used by [show] and pure-JVM unit tests. */
    @JvmStatic
    internal fun buildPayload(
        rawTag: String?,
        rawTitle: String?,
        rawBody: String?,
        silent: Boolean,
        rawCascadeId: String?
    ): Payload {
        val safeCascadeId = sanitizeCascadeId(rawCascadeId)
        val safeTag = sanitizeTag(rawTag, safeCascadeId)
        val androidTag = buildAndroidTag(safeTag)
        val id = stableNotificationId(safeTag)
        val safeTitle = sanitizeTitle(rawTitle)
        val safeBody = sanitizeBody(rawBody)
        val channelId = resolveChannelId(silent)
        return Payload(safeTag, androidTag, id, safeTitle, safeBody, silent, safeCascadeId, channelId)
    }

    @JvmStatic
    internal fun resolveChannelId(silent: Boolean): String =
        if (silent) SILENT_CHANNEL_ID else CHANNEL_ID

    @JvmStatic
    internal fun buildAndroidTag(safeTag: String): String =
        NOTIFICATION_TAG_PREFIX + safeTag

    @JvmStatic
    internal fun isAgentNotificationTag(androidTag: String?): Boolean =
        androidTag != null && androidTag.startsWith(NOTIFICATION_TAG_PREFIX)

    /**
     * Deterministically hashes `key` into `[NOTIFICATION_ID_BASE,
     * NOTIFICATION_ID_BASE + NOTIFICATION_ID_SPAN)` using 32-bit FNV-1a.
     */
    @JvmStatic
    fun stableNotificationId(key: String?): Int {
        val input = if (key.isNullOrEmpty()) DEFAULT_TAG else key
        var hash = 0x811c9dc5.toInt()
        for (i in 0 until input.length) {
            hash = hash xor input[i].code
            hash *= 0x01000193
        }
        val positive = hash and 0x7fffffff
        return NOTIFICATION_ID_BASE + (positive % NOTIFICATION_ID_SPAN)
    }

    /**
     * Sanitizes notification title: replaces control characters with spaces,
     * collapses whitespace, clamps to [MAX_TITLE_CHARS], and defaults
     * to `"Paragrav"` if blank.
     */
    @JvmStatic
    fun sanitizeTitle(raw: String?): String {
        if (raw == null) return DEFAULT_TITLE
        val sb = StringBuilder(minOf(raw.length, MAX_TITLE_CHARS))
        var lastWasSpace = true
        for (i in 0 until raw.length) {
            val c = raw[i]
            val code = c.code
            val isCtrlOrWs = code <= 0x20 || code == 0x7f || (code in 0x80..0x9f)
            if (isCtrlOrWs) {
                if (!lastWasSpace) {
                    sb.append(' ')
                    lastWasSpace = true
                }
            } else {
                sb.append(c)
                lastWasSpace = false
            }
            if (sb.length >= MAX_TITLE_CHARS) break
        }
        val result = sb.toString().trim()
        return if (result.isEmpty()) DEFAULT_TITLE else result
    }

    /**
     * Sanitizes notification body: normalizes line endings, strips unsafe C0/C1
     * control characters (preserving newlines), trims, and clamps to
     * [MAX_BODY_CHARS] with an ellipsis when truncated.
     */
    @JvmStatic
    fun sanitizeBody(raw: String?): String {
        if (raw == null) return ""
        val sb = StringBuilder(minOf(raw.length, MAX_BODY_CHARS + 4))
        var prevCr = false
        var truncated = false
        for (i in 0 until raw.length) {
            var c = raw[i]
            if (c == '\r') {
                prevCr = true
                if (sb.length < MAX_BODY_CHARS) {
                    sb.append('\n')
                } else {
                    truncated = true
                    break
                }
                continue
            }
            if (c == '\n') {
                if (prevCr) {
                    prevCr = false
                    continue
                }
                if (sb.length < MAX_BODY_CHARS) {
                    sb.append('\n')
                } else {
                    truncated = true
                    break
                }
                continue
            }
            prevCr = false
            val code = c.code
            if (c == '\t') {
                c = ' '
            } else if (code < 0x20 || code == 0x7f || (code in 0x80..0x9f)) {
                continue
            }
            if (sb.length < MAX_BODY_CHARS) {
                sb.append(c)
            } else {
                truncated = true
                break
            }
        }
        val trimmed = sb.toString().trim()
        if (truncated && trimmed.length >= 3) {
            val keep = minOf(trimmed.length, MAX_BODY_CHARS - 3)
            return trimmed.substring(0, keep).trim() + "..."
        }
        return trimmed
    }

    /**
     * Sanitizes a notification tag, falling back to `fallbackCascadeId`
     * and finally `"agent"` when blank.
     */
    @JvmStatic
    fun sanitizeTag(rawTag: String?, fallbackCascadeId: String?): String {
        val safe = sanitizeTagOrEmpty(rawTag)
        if (safe.isNotEmpty()) return safe
        val fallback = sanitizeTagOrEmpty(fallbackCascadeId)
        return if (fallback.isEmpty()) DEFAULT_TAG else fallback
    }

    private fun sanitizeTagOrEmpty(raw: String?): String {
        if (raw == null) return ""
        val sb = StringBuilder(minOf(raw.length, MAX_TAG_CHARS))
        for (i in 0 until raw.length) {
            val c = raw[i]
            val code = c.code
            if (code <= 0x20 || code >= 0x7f) continue
            sb.append(c)
            if (sb.length >= MAX_TAG_CHARS) break
        }
        return sb.toString()
    }

    /**
     * Validates and sanitizes a conversation `cascadeId` into a strict safe
     * identifier (`[a-zA-Z0-9._:-]`, up to [MAX_CASCADE_ID_CHARS]
     * chars, rejecting `..`). Returns `""` if invalid or absent.
     */
    @JvmStatic
    fun sanitizeCascadeId(raw: String?): String {
        if (raw == null) return ""
        val trimmed = raw.trim()
        if (trimmed.isEmpty() || trimmed.length > MAX_CASCADE_ID_CHARS) return ""
        if (trimmed.contains("..")) return ""
        for (i in 0 until trimmed.length) {
            val c = trimmed[i]
            val ok = (c in 'a'..'z')
                || (c in 'A'..'Z')
                || (c in '0'..'9')
                || c == '.' || c == '_' || c == '-' || c == ':'
            if (!ok) return ""
        }
        return trimmed
    }
}
