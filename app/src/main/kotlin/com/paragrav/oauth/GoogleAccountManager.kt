package com.paragrav.oauth

import android.content.Context
import android.os.Handler
import android.os.Looper
import android.system.Os
import android.util.Log
import android.widget.Toast
import com.paragrav.ai.AiModelManager
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.core.CoreRuntimeState
import com.paragrav.core.CoreServerService
import com.paragrav.util.IoUtil
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Thread-safe persistent multi-account Google OAuth vault and automatic quota
 * failover coordinator.
 *
 * Persists account snapshots in `<filesDir>/.gemini/agy-google-accounts.json`
 * with `0600` permissions and swaps `jetski-standalone-oauth-token`
 * atomically without calling `authLogout` (preserving refresh tokens).
 */
object GoogleAccountManager {

    private const val TAG = "GoogleAccountManager"
    private const val VAULT_FILE_NAME = "agy-google-accounts.json"

    private val LOCK = Any()
    /** Serializes account-switch / logout / core-restart transitions (lock order: SWITCH_LOCK -> LOCK). */
    private val SWITCH_LOCK = Any()
    private val mainHandler: Handler by lazy { Handler(Looper.getMainLooper()) }
    private val asyncSyncInFlight = AtomicBoolean(false)
    private var cachedState: GoogleAccountPool.PoolState? = null
    private var vaultLoadFailedTransiently: Boolean = false
    @Volatile
    private var cachedPendingAddAccount: Boolean? = null

    @JvmStatic
    fun vaultFile(context: Context?): File? {
        if (context == null) {
            return null
        }
        val app = context.applicationContext ?: context
        return File(File(app.filesDir, OAuthConstants.TOKEN_DIR), VAULT_FILE_NAME)
    }

    @JvmStatic
    fun isPendingAddAccount(context: Context?): Boolean {
        val cached = cachedPendingAddAccount
        if (cached != null) {
            return cached
        }
        if (context == null) {
            return false
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            return state.pendingAddAccount
        }
    }

    /**
     * Imports or refreshes the active `jetski-standalone-oauth-token` into
     * the vault. Completes any pending "Add Google Account" flow if a valid token
     * is now on disk. Skips disk write + `fsync()` when the active account token
     * is already identical and healthy.
     */
    @JvmStatic
    fun syncActiveTokenFromDisk(context: Context?) {
        if (context == null) {
            return
        }
        val app = context.applicationContext ?: context
        var newEmailToast: String? = null
        synchronized(SWITCH_LOCK) {
            synchronized(LOCK) {
                val state = loadStateLocked(app)
                val diskToken = readDiskTokenLocked(app)
                val now = System.currentTimeMillis()
                val preserveActive = CloudCodeHybridProxy.hasSwitchedAccountOverride()
                val sync = GoogleAccountPool.syncDiskTokenIntoPool(state, diskToken, now, preserveActive)
                if (sync.changed && sync.entry != null) {
                    if (sync.completedPendingAdd) {
                        newEmailToast = if (sync.entry.email.isNotEmpty()) {
                            "Added Google account: ${sync.entry.email}"
                        } else {
                            "Added new Google account"
                        }
                    } else if (sync.activeChanged) {
                        Log.i(TAG, "Active Google account synced: ${sync.entry.id}")
                    }
                    saveStateLocked(app, state)
                }
            }
        }
        if (newEmailToast != null) {
            showToast(app, newEmailToast)
        }
    }

    /**
     * Runs [syncActiveTokenFromDisk] on a coalesced daemon thread so `Activity.onResume()`
     * never blocks the main UI thread on vault disk I/O or lock contention.
     */
    @JvmStatic
    fun syncActiveTokenFromDiskAsync(context: Context?) {
        val app = context?.applicationContext ?: context ?: return
        if (!asyncSyncInFlight.compareAndSet(false, true)) {
            return
        }
        val t = Thread({
            try {
                syncActiveTokenFromDisk(app)
            } catch (_: Throwable) {
            } finally {
                asyncSyncInFlight.set(false)
            }
        }, "AgyTokenSync")
        t.isDaemon = true
        t.start()
    }

    @JvmStatic
    fun getAccountsStatusJson(context: Context?): String {
        if (context == null) {
            return """{"ok":false,"error":"null context"}"""
        }
        val app = context.applicationContext ?: context
        val byokEnabled = isByokEnabled(app)
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            syncActiveTokenLocked(app, state, System.currentTimeMillis())
            val hasDiskToken = OAuthTokenStore.hasToken(app)
            return GoogleAccountPool.toSafePublicJson(
                state,
                System.currentTimeMillis(),
                hasDiskToken,
                byokEnabled,
            ).toString()
        }
    }

    @JvmStatic
    fun updateUserMetadata(
        context: Context?,
        email: String?,
        displayName: String?,
        planName: String?,
        quotaSummary: String?,
    ) {
        updateUserMetadata(context, email, displayName, planName, quotaSummary, "")
    }

    @JvmStatic
    fun updateUserMetadata(
        context: Context?,
        email: String?,
        displayName: String?,
        planName: String?,
        quotaSummary: String?,
        quotaModelsJson: String?,
    ) {
        if (context == null) {
            return
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val now = System.currentTimeMillis()
            val state = loadStateLocked(app)
            val target = GoogleAccountPool.resolveActiveMetadataTarget(state, email)
            if (target == null) {
                if (email != null && email.trim().isNotEmpty()) {
                    Log.w(TAG, "Ignoring stale metadata/quota sync for non-active email: $email")
                }
                return
            }
            var changed = false
            if (email != null && email.trim().isNotEmpty() && target.email.isEmpty()) {
                target.email = email.trim()
                changed = true
            }
            if (displayName != null && displayName.trim().isNotEmpty() &&
                displayName.trim() != target.displayName
            ) {
                target.displayName = displayName.trim()
                changed = true
            }
            if (planName != null && planName.trim().isNotEmpty() &&
                planName.trim() != target.planName
            ) {
                target.planName = planName.trim()
                changed = true
            }
            if (quotaSummary != null && quotaSummary.trim().isNotEmpty() &&
                quotaSummary.trim() != target.quotaSummary
            ) {
                target.quotaSummary = quotaSummary.trim()
                changed = true
            }
            if (quotaModelsJson != null && quotaModelsJson.trim().isNotEmpty()) {
                try {
                    val arr = JSONArray(quotaModelsJson)
                    val parsedModels = ArrayList<GoogleAccountPool.ModelQuota>(arr.length())
                    for (i in 0 until arr.length()) {
                        val mo = arr.optJSONObject(i) ?: continue
                        val lbl = mo.optString("label", "").trim()
                        if (lbl.isEmpty()) continue
                        parsedModels.add(
                            GoogleAccountPool.ModelQuota(
                                lbl,
                                mo.optString("family", ""),
                                mo.optInt("remainingPercent", -1),
                                mo.optLong("resetTimeMs", 0L),
                                mo.optBoolean("disabled", false),
                            ),
                        )
                    }
                    val modelsChanged = !GoogleAccountPool.areQuotaModelsEqual(target.quotaModels, parsedModels)
                    if (modelsChanged) {
                        target.quotaModels.clear()
                        target.quotaModels.addAll(parsedModels)
                        changed = true
                    }
                    target.quotaUpdatedAtMs = now
                    if (GoogleAccountPool.STATUS_EXHAUSTED == target.status &&
                        (
                            GoogleAccountPool.hasRemainingClaudeQuota(target, now) ||
                                GoogleAccountPool.hasAnyModelAvailable(target, now)
                            )
                    ) {
                        target.status = GoogleAccountPool.STATUS_HEALTHY
                        target.cooldownUntilMs = 0L
                        target.exhaustedModel = ""
                        target.lastError = ""
                        changed = true
                    }
                } catch (e: Exception) {
                    Log.w(TAG, "Failed to parse quotaModelsJson: ${e.message}")
                }
            }
            if (changed) {
                saveStateLocked(app, state)
            }
        }
    }

    @JvmStatic
    fun updateSettings(
        context: Context?,
        autoSwitchEnabled: Boolean,
        defaultCooldownSeconds: Int,
    ): String {
        if (context == null) {
            return """{"ok":false,"error":"null context"}"""
        }
        val app = context.applicationContext ?: context
        val byokEnabled = isByokEnabled(app)
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            state.autoSwitchEnabled = false
            state.defaultCooldownSeconds = GoogleAccountPool.clampCooldownSeconds(defaultCooldownSeconds)
            saveStateLocked(app, state)
            return GoogleAccountPool.toSafePublicJson(
                state,
                System.currentTimeMillis(),
                OAuthTokenStore.hasToken(app),
                byokEnabled,
            ).toString()
        }
    }

    /**
     * Snapshots the current active account, removes only the local disk token file
     * (never calling `authLogout`), and restarts `language_server`
     * so the user can sign into an additional Google account.
     */
    @JvmStatic
    fun beginAddAccount(context: Context?): String {
        if (context == null) {
            return """{"ok":false,"error":"null context"}"""
        }
        val app = context.applicationContext ?: context
        synchronized(SWITCH_LOCK) {
            synchronized(LOCK) {
                val now = System.currentTimeMillis()
                val state = loadStateLocked(app)
                syncActiveTokenLocked(app, state, now)

                if (state.activeAccountId.trim().isNotEmpty()) {
                    state.previousAccountId = state.activeAccountId.trim()
                }
                state.pendingAddAccount = true
                saveStateLocked(app, state)

                if (!OAuthTokenStore.deleteTokenFiles(app)) {
                    Log.w(TAG, "Could not delete disk token file before adding account")
                }
                Log.i(TAG, "Starting add-account flow (previous=${state.previousAccountId})")
            }
            CloudCodeHybridProxy.clearSwitchedAccountOverride()
            CoreServerService.restartCore(app)
        }
        return getAccountsStatusJson(app)
    }

    /**
     * Switches back to the remembered/active saved Google account without a fresh OAuth
     * login, or starts the add-account flow when no valid saved account exists.
     */
    @JvmStatic
    fun resumeSavedAccountOrBeginAdd(context: Context?): String {
        if (context == null) {
            return """{"ok":false,"switched":false,"error":"null context"}"""
        }
        val app = context.applicationContext ?: context
        var targetId: String? = null
        synchronized(LOCK) {
            val now = System.currentTimeMillis()
            val state = loadStateLocked(app)
            syncActiveTokenLocked(app, state, now)
            val target = GoogleAccountPool.selectRestoreAccount(state, now)
            if (target != null && GoogleAccountPool.isValidTokenJson(target.tokenJson)) {
                targetId = target.id
            }
        }
        if (targetId != null) {
            return switchToAccount(app, targetId, "Resumed saved Google account", false)
        }
        return beginAddAccount(app)
    }

    /**
     * Cancels an in-flight add-account flow and restores the previous (or first
     * available) Google account token back to disk.
     */
    @JvmStatic
    fun cancelAddAccount(context: Context?): String {
        if (context == null) {
            return """{"ok":false,"error":"null context"}"""
        }
        val app = context.applicationContext ?: context
        synchronized(SWITCH_LOCK) {
            var restored = false
            val wasPending: Boolean
            synchronized(LOCK) {
                val now = System.currentTimeMillis()
                val state = loadStateLocked(app)
                wasPending = state.pendingAddAccount
                state.pendingAddAccount = false

                var target = GoogleAccountPool.findById(state, state.previousAccountId)
                if (target == null || !GoogleAccountPool.isValidTokenJson(target.tokenJson)) {
                    target = GoogleAccountPool.findById(state, state.activeAccountId)
                }
                if ((target == null || !GoogleAccountPool.isValidTokenJson(target.tokenJson)) &&
                    state.accounts.isNotEmpty()
                ) {
                    target = state.accounts[0]
                }
                state.previousAccountId = ""

                if (target != null && GoogleAccountPool.isValidTokenJson(target.tokenJson)) {
                    if (writeDiskTokenLocked(app, target.tokenJson)) {
                        state.activeAccountId = target.id
                        target.lastUsedAtMs = now
                        restored = true
                    }
                }
                saveStateLocked(app, state)
            }
            if (restored || wasPending) {
                CloudCodeHybridProxy.clearSwitchedAccountOverride()
                CoreServerService.restartCore(app)
            }
        }
        return getAccountsStatusJson(app)
    }

    /** Clears a pending add-account flag without touching tokens (used when BYOK is saved from login). */
    @JvmStatic
    fun clearPendingAddAccount(context: Context?) {
        if (context == null) {
            return
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            if (state.pendingAddAccount) {
                state.pendingAddAccount = false
                saveStateLocked(app, state)
            }
        }
    }

    /**
     * Disconnects the active Google login (keeping saved accounts in the vault) and restarts
     * `language_server` in local No-Login BYOK Gateway mode.
     */
    @JvmStatic
    fun enterLocalByokMode(context: Context?): Boolean {
        if (context == null) {
            return false
        }
        val app = context.applicationContext ?: context
        synchronized(SWITCH_LOCK) {
            synchronized(LOCK) {
                val now = System.currentTimeMillis()
                val state = loadStateLocked(app)
                syncActiveTokenLocked(app, state, now)
                GoogleAccountPool.markLocalByokEntered(state)
                saveStateLocked(app, state)
                if (!OAuthTokenStore.deleteTokenFiles(app)) {
                    Log.w(TAG, "Could not delete disk token file when entering BYOK mode")
                }
            }
            CloudCodeHybridProxy.clearSwitchedAccountOverride()
            CoreServerService.restartCore(app)
        }
        return true
    }

    /** Returns a defensive copy of a specific Google account entry by ID without triggering disk sync. */
    @JvmStatic
    fun getAccountCopyById(context: Context?, accountId: String?): GoogleAccountPool.AccountEntry? {
        if (context == null || accountId == null || accountId.trim().isEmpty()) {
            return null
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            return GoogleAccountPool.findById(state, accountId.trim())?.copy()
        }
    }

    /** Returns a defensive copy of the currently active Google account entry, or null. */
    @JvmStatic
    fun getActiveAccountCopy(context: Context?): GoogleAccountPool.AccountEntry? {
        if (context == null) {
            return null
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            syncActiveTokenLocked(app, state, System.currentTimeMillis())
            val active = GoogleAccountPool.findById(state, state.activeAccountId)
            if (active != null) {
                return active.copy()
            }
            if (state.accounts.isNotEmpty()) {
                return state.accounts[0].copy()
            }
            return null
        }
    }

    /** Persists a refreshed OAuth token JSON back to the vault and disk file if still active. */
    @JvmStatic
    fun updateAccountTokenJson(context: Context?, accountId: String?, updatedTokenJson: String?) {
        if (context == null || accountId == null || updatedTokenJson == null ||
            !GoogleAccountPool.isValidTokenJson(updatedTokenJson)
        ) {
            return
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            val trimmedId = accountId.trim()
            val entry = GoogleAccountPool.findById(state, trimmedId)
            if (entry != null) {
                entry.tokenJson = updatedTokenJson
                if (trimmedId == state.activeAccountId) {
                    writeDiskTokenLocked(app, updatedTokenJson)
                }
                saveStateLocked(app, state)
            }
        }
    }

    @JvmStatic
    fun switchToAccount(
        context: Context?,
        accountId: String?,
        reason: String?,
        automatic: Boolean,
    ): String {
        if (context == null || accountId == null || accountId.trim().isEmpty()) {
            return """{"ok":false,"switched":false,"error":"invalid accountId"}"""
        }
        val app = context.applicationContext ?: context
        var toastMsg: String? = null
        var switched = false
        var seamless = false
        var errorMsg: String? = null
        var switchedTargetCopy: GoogleAccountPool.AccountEntry? = null

        synchronized(SWITCH_LOCK) {
            synchronized(LOCK) {
                val now = System.currentTimeMillis()
                val state = loadStateLocked(app)
                syncActiveTokenLocked(app, state, now)

                val target = GoogleAccountPool.findById(state, accountId.trim())
                if (target == null || !GoogleAccountPool.isValidTokenJson(target.tokenJson)) {
                    errorMsg = "Target Google account not found or missing token"
                } else {
                    val current = GoogleAccountPool.findById(state, state.activeAccountId)
                    if (writeDiskTokenLocked(app, target.tokenJson)) {
                        val fromId = current?.id ?: ""
                        val fromEmail = current?.email ?: ""
                        state.activeAccountId = target.id
                        state.pendingAddAccount = false
                        state.previousAccountId = ""
                        target.lastUsedAtMs = now
                        if (automatic) {
                            state.lastAutoSwitchAtMs = now
                        }
                        GoogleAccountPool.recordSwitchEvent(
                            state,
                            GoogleAccountPool.SwitchEvent(
                                now,
                                fromId,
                                fromEmail,
                                target.id,
                                target.email,
                                reason ?: if (automatic) "Quota exhausted" else "Manual switch",
                                automatic,
                            ),
                        )
                        saveStateLocked(app, state)
                        switched = true
                        switchedTargetCopy = target.copy()
                        val label = target.email.ifEmpty { target.id }
                        toastMsg = if (automatic) {
                            "Quota limit reached \u2014 switched to $label"
                        } else {
                            "Switched Google account to $label"
                        }
                        Log.i(TAG, "Switched active account -> ${target.id} (auto=$automatic)")
                    } else {
                        errorMsg = "Failed to write OAuth token file"
                    }
                }
            }

            if (switched) {
                showToast(app, toastMsg)
                val canSeamless = CoreRuntimeState.serverUrl != null && !AiModelManager.isCoreRunningInGatewayMode()
                val targetCopy = switchedTargetCopy
                if (canSeamless && targetCopy != null) {
                    val res = CloudCodeHybridProxy.onActiveAccountSwitched(app, targetCopy)
                    if (CloudCodeHybridProxy.shouldRestartCoreAfterFailedTransition(app, res)) {
                        Log.w(TAG, "Seamless Direct->Proxy switch failed; restarting core for account ${targetCopy.id}")
                        CoreServerService.restartCore(app)
                        seamless = false
                    } else if (res == CloudCodeHybridProxy.TransitionResult.SKIPPED_CORE_RESTARTING) {
                        Log.i(TAG, "Core already restarting during account switch to ${targetCopy.id}; skipping duplicate restart")
                        seamless = false
                    } else if (res == CloudCodeHybridProxy.TransitionResult.RPC_FAILED) {
                        val stillRunning = CoreRuntimeState.serverUrl != null && !CoreRuntimeState.restarting
                        if (stillRunning && CloudCodeHybridProxy.isCoreRoutedThroughProxy()) {
                            Log.w(
                                TAG,
                                "Proxy->Proxy SetCloudCodeURL cache invalidation RPC failed for account ${targetCopy.id}; " +
                                    "local proxy token override remains active without core restart",
                            )
                            seamless = true
                        } else {
                            Log.i(
                                TAG,
                                "Core restarting after SetCloudCodeURL RPC failure for account ${targetCopy.id}; skipping duplicate restart",
                            )
                            seamless = false
                        }
                    } else {
                        seamless = true
                    }
                } else {
                    CoreServerService.restartCore(app)
                }
            }
        }

        return try {
            val res = JSONObject(getAccountsStatusJson(app))
            res.put("switched", switched)
            res.put("seamless", seamless)
            val targetCopy = switchedTargetCopy
            if (targetCopy != null) {
                res.put("activeEmail", targetCopy.email)
                res.put("activeDisplayName", targetCopy.displayName)
            }
            if (errorMsg != null) {
                res.put("error", errorMsg)
                res.put("ok", false)
            }
            res.toString()
        } catch (_: Exception) {
            """{"ok":$switched,"switched":$switched,"seamless":$seamless}"""
        }
    }

    /**
     * Auto-switch is disabled; returns status without switching accounts.
     */
    @JvmStatic
    fun reportQuotaExhausted(
        context: Context?,
        modelLabel: String?,
        resetTimestamp: String?,
        reason: String?,
    ): String {
        if (context == null) {
            return """{"ok":false,"switched":false}"""
        }
        val app = context.applicationContext ?: context
        val byokEnabled = isByokEnabled(app)
        synchronized(LOCK) {
            return buildExhaustedResponse(
                app,
                loadStateLocked(app),
                System.currentTimeMillis(),
                false,
                "Auto-switch disabled",
                false,
                byokEnabled,
            )
        }
    }

    /**
     * Observes `language_server` stdout/stderr lines to detect login completion.
     */
    @JvmStatic
    fun observeCoreLogLine(context: Context?, line: String?) {
        if (context == null || line == null || line.isEmpty()) {
            return
        }
        if (line.contains("Auth succeeded")) {
            syncActiveTokenFromDisk(context)
        }
    }

    @JvmStatic
    fun setAccountEnabled(context: Context?, accountId: String?, enabled: Boolean): String {
        if (context == null || accountId == null) {
            return """{"ok":false}"""
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            val entry = GoogleAccountPool.findById(state, accountId.trim())
            if (entry != null) {
                entry.enabled = enabled
                saveStateLocked(app, state)
            }
        }
        return getAccountsStatusJson(app)
    }

    @JvmStatic
    fun moveAccountPriority(context: Context?, accountId: String?, delta: Int): String {
        if (context == null || accountId == null || delta == 0) {
            return getAccountsStatusJson(context)
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            GoogleAccountPool.renumberPriorities(state)
            val trimmedId = accountId.trim()
            var idx = -1
            for (i in state.accounts.indices) {
                if (trimmedId == state.accounts[i].id) {
                    idx = i
                    break
                }
            }
            if (idx >= 0) {
                val targetIdx = idx + if (delta < 0) -1 else 1
                if (targetIdx >= 0 && targetIdx < state.accounts.size) {
                    val a = state.accounts[idx]
                    val b = state.accounts[targetIdx]
                    val tmp = a.priority
                    a.priority = b.priority
                    b.priority = tmp
                    GoogleAccountPool.renumberPriorities(state)
                    saveStateLocked(app, state)
                }
            }
        }
        return getAccountsStatusJson(app)
    }

    @JvmStatic
    fun resetAccountCooldown(context: Context?, accountId: String?): String {
        if (context == null) {
            return """{"ok":false}"""
        }
        val app = context.applicationContext ?: context
        synchronized(LOCK) {
            val state = loadStateLocked(app)
            val targetId = accountId?.trim() ?: ""
            for (entry in state.accounts) {
                if (targetId.isEmpty() || targetId == entry.id) {
                    entry.status = GoogleAccountPool.STATUS_HEALTHY
                    entry.cooldownUntilMs = 0L
                    entry.exhaustedModel = ""
                    entry.lastError = ""
                }
            }
            saveStateLocked(app, state)
        }
        return getAccountsStatusJson(app)
    }

    @JvmStatic
    fun removeAccount(context: Context?, accountId: String?): String {
        if (context == null || accountId == null || accountId.trim().isEmpty()) {
            return """{"ok":false}"""
        }
        val app = context.applicationContext ?: context
        synchronized(SWITCH_LOCK) {
            var needRestart = false
            synchronized(LOCK) {
                val now = System.currentTimeMillis()
                val state = loadStateLocked(app)
                val id = accountId.trim()
                val wasActive = id == state.activeAccountId

                var removed: GoogleAccountPool.AccountEntry? = null
                for (i in state.accounts.indices) {
                    if (id == state.accounts[i].id) {
                        removed = state.accounts.removeAt(i)
                        break
                    }
                }
                if (removed != null) {
                    GoogleAccountPool.renumberPriorities(state)
                    if (wasActive) {
                        state.activeAccountId = ""
                        var replacement = GoogleAccountPool.selectNextHealthyAccount(state, "", now)
                        if (replacement == null && state.accounts.isNotEmpty()) {
                            replacement = state.accounts[0]
                        }
                        if (replacement != null && writeDiskTokenLocked(app, replacement.tokenJson)) {
                            state.activeAccountId = replacement.id
                            replacement.lastUsedAtMs = now
                            needRestart = true
                        } else {
                            OAuthTokenStore.deleteTokenFiles(app)
                            needRestart = true
                        }
                    }
                    saveStateLocked(app, state)
                }
            }
            if (needRestart) {
                CloudCodeHybridProxy.clearSwitchedAccountOverride()
                CoreServerService.restartCore(app)
            }
        }
        return getAccountsStatusJson(app)
    }

    // -------------------------------------------------------------------------
    // Internal Helpers (called under LOCK)
    // -------------------------------------------------------------------------

    private fun loadStateLocked(app: Context): GoogleAccountPool.PoolState {
        val existing = cachedState
        if (existing != null) {
            return existing
        }
        val f = vaultFile(app)
        if (f != null && f.isFile && f.length() > 0L) {
            try {
                FileInputStream(f).use { input ->
                    val raw = IoUtil.readAll(input, "UTF-8")
                    if (raw.trim().isNotEmpty()) {
                        val loaded = GoogleAccountPool.fromVaultJson(JSONObject(raw))
                        loaded.autoSwitchEnabled = false
                        vaultLoadFailedTransiently = false
                        cachedState = loaded
                        cachedPendingAddAccount = loaded.pendingAddAccount
                        return loaded
                    }
                }
            } catch (e: JSONException) {
                // Never log e.message from JSONException: JSONTokener embeds raw JSON containing OAuth tokens.
                Log.w(TAG, "Corrupt Google account vault JSON (${e.javaClass.simpleName}); backing up before reset")
                try {
                    val backup = File(f.parentFile, "${f.name}.corrupt.${System.currentTimeMillis()}")
                    f.renameTo(backup)
                } catch (_: Throwable) {
                }
            } catch (e: IOException) {
                // Transient read error: do NOT cache an empty state or overwrite the existing disk vault.
                Log.w(TAG, "Transient I/O error reading Google account vault (${e.javaClass.simpleName})")
                vaultLoadFailedTransiently = true
                return GoogleAccountPool.PoolState().apply {
                    autoSwitchEnabled = false
                }
            } catch (e: Exception) {
                Log.w(TAG, "Failed to load Google account vault (${e.javaClass.simpleName})")
                vaultLoadFailedTransiently = true
                return GoogleAccountPool.PoolState().apply {
                    autoSwitchEnabled = false
                }
            }
        }
        val fresh = GoogleAccountPool.PoolState().apply {
            autoSwitchEnabled = false
        }
        vaultLoadFailedTransiently = false
        cachedState = fresh
        cachedPendingAddAccount = fresh.pendingAddAccount
        return fresh
    }

    private fun saveStateLocked(app: Context, state: GoogleAccountPool.PoolState) {
        val f = vaultFile(app)
        if (vaultLoadFailedTransiently && state.accounts.isEmpty() && f != null && f.isFile && f.length() > 0L) {
            Log.w(TAG, "Skipping vault overwrite after transient load failure to preserve existing accounts")
            return
        }
        cachedState = state
        cachedPendingAddAccount = state.pendingAddAccount
        if (f == null) return
        try {
            writeSecretFileAtomic(f, "${GoogleAccountPool.toVaultJson(state).toString(2)}\n")
            vaultLoadFailedTransiently = false
        } catch (e: Exception) {
            Log.w(TAG, "Failed to save Google account vault: ${e.message}")
        }
    }

    private fun syncActiveTokenLocked(app: Context, state: GoogleAccountPool.PoolState, now: Long) {
        val diskToken = readDiskTokenLocked(app)
        val preserveActive = CloudCodeHybridProxy.hasSwitchedAccountOverride()
        val sync = GoogleAccountPool.syncDiskTokenIntoPool(state, diskToken, now, preserveActive)
        if (sync.changed) {
            saveStateLocked(app, state)
        }
    }

    private fun readDiskTokenLocked(app: Context): String {
        val file = OAuthTokenStore.activeTokenFile(app)
        if (file == null || !file.isFile || file.length() == 0L) {
            return ""
        }
        try {
            FileInputStream(file).use { input ->
                val raw = IoUtil.readAll(input, "UTF-8")
                if (GoogleAccountPool.isValidTokenJson(raw)) {
                    return raw
                }
            }
        } catch (_: Exception) {
        }
        return ""
    }

    private fun writeDiskTokenLocked(app: Context, tokenJson: String): Boolean {
        if (!GoogleAccountPool.isValidTokenJson(tokenJson)) {
            return false
        }
        if (!OAuthTokenStore.writeUnifiedToken(app, tokenJson)) {
            Log.w(TAG, "Failed to write disk OAuth token")
            return false
        }
        val unified = OAuthTokenStore.unifiedTokenFile(app)
        if (unified != null && unified.isFile) {
            applyPrivateMode(unified)
        }
        val session = OAuthTokenStore.unifiedSessionFile(app)
        if (session != null && session.isFile) {
            applyPrivateMode(session)
        }
        return try {
            // Keep legacy path consistent if it exists (or remove stale copy).
            val legacy = OAuthTokenStore.legacyTokenFile(app)
            if (legacy != null && legacy.exists() && !legacy.delete()) {
                writeSecretFileAtomic(legacy, tokenJson)
            }
            true
        } catch (e: Exception) {
            Log.w(TAG, "Failed to sync legacy disk OAuth token: ${e.message}")
            true
        }
    }

    @Throws(IOException::class)
    private fun writeSecretFileAtomic(target: File, content: String) {
        val parent = target.parentFile
            ?: throw IOException("No parent directory for ${target.path}")
        if (!parent.exists() && !parent.mkdirs() && !parent.isDirectory) {
            throw IOException("Failed to create parent directory: ${parent.path}")
        }
        val tmp = File(parent, ".${target.name}.${UUID.randomUUID()}.tmp")
        var moved = false
        try {
            if (!tmp.createNewFile()) {
                throw IOException("Failed to create temp file: ${tmp.path}")
            }
            // Enforce owner-only 0600 permissions BEFORE writing any secret bytes.
            applyPrivateMode(tmp)
            FileOutputStream(tmp).use { out ->
                out.write(content.toByteArray(StandardCharsets.UTF_8))
                out.flush()
                try {
                    out.fd.sync()
                } catch (_: IOException) {
                }
            }
            applyPrivateMode(tmp)
            try {
                Os.rename(tmp.absolutePath, target.absolutePath)
                if (!tmp.exists() && target.exists()) {
                    moved = true
                }
            } catch (_: Throwable) {
            }
            if (!moved) {
                if (tmp.renameTo(target)) {
                    moved = true
                } else {
                    if (target.exists()) {
                        target.delete()
                    }
                    if (!tmp.renameTo(target)) {
                        throw IOException("Failed to move ${tmp.path} to ${target.path}")
                    }
                    moved = true
                }
            }
        } finally {
            if (!moved) {
                tmp.delete()
            }
        }
    }

    private fun applyPrivateMode(f: File?) {
        if (f == null || !f.exists()) {
            return
        }
        try {
            Os.chmod(f.absolutePath, 0x180) // 0600 (rw-------)
        } catch (_: Throwable) {
        }
        try {
            f.setReadable(false, false)
            f.setReadable(true, true)
            f.setWritable(false, false)
            f.setWritable(true, true)
        } catch (_: Throwable) {
        }
    }

    private fun isByokEnabled(app: Context): Boolean {
        return try {
            AiModelManager.getConfig(app).optBoolean("enabled", false)
        } catch (_: Throwable) {
            false
        }
    }

    private fun buildExhaustedResponse(
        app: Context,
        state: GoogleAccountPool.PoolState,
        now: Long,
        switched: Boolean,
        detail: String?,
        claudeHasQuota: Boolean,
        byokEnabled: Boolean,
    ): String {
        val res = GoogleAccountPool.toSafePublicJson(state, now, OAuthTokenStore.hasToken(app), byokEnabled)
        try {
            res.put("switched", switched)
            res.put("claudeHasQuota", claudeHasQuota)
            if (detail != null && detail.isNotEmpty()) {
                res.put("reason", detail)
            }
        } catch (_: Exception) {
        }
        return res.toString()
    }

    private fun showToast(app: Context, msg: String?) {
        if (msg == null || msg.trim().isEmpty()) {
            return
        }
        mainHandler.post {
            try {
                Toast.makeText(app, msg, Toast.LENGTH_LONG).show()
            } catch (_: Throwable) {
            }
        }
    }
}
