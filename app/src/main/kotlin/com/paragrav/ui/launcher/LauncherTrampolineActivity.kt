package com.paragrav.ui.launcher

import android.app.Activity
import android.app.ActivityOptions
import android.content.Intent
import android.os.Bundle
import com.paragrav.core.CoreServerService
import com.paragrav.ui.MainActivity

/**
 * Lightweight launcher trampoline base for [LauncherDarkActivity] and
 * [LauncherLightActivity].
 *
 * Each concrete subclass is declared as a real `<activity>` with its own fixed
 * launcher icon (`@mipmap/ic_launcher_dark` / `@mipmap/ic_launcher_light`) and
 * OS starting-window theme (`@style/SplashThemeDark` / `@style/SplashThemeLight`),
 * isolated in `taskAffinity=""` + `excludeFromRecents="true"` + `noHistory="true"`.
 *
 * Immediately forwarding into [MainActivity] and finishing keeps [MainActivity]
 * (which is never disabled) as the sole live `ActivityRecord` and Recents task
 * root. That allows `LauncherIconSwitcher` to swap `LauncherDarkActivity` and
 * `LauncherLightActivity` cleanly on `onStop()` / background theme transitions
 * with `DONT_KILL_APP` without Android's `FinishDisabledPackageActivitiesHelper`
 * or `RecentTasks` ever force-finishing the live app or dropping its Task.
 */
abstract class LauncherTrampolineActivity : Activity() {

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        activeTrampolineClass = javaClass
        CoreServerService.cancelPendingProcessExit()
        try {
            val forward = buildForwardIntent(this, intent)
            try {
                val options = ActivityOptions.makeCustomAnimation(this, 0, 0).toBundle()
                startActivity(forward, options)
            } catch (_: Throwable) {
                startActivity(forward)
            }
        } catch (_: Throwable) {
        } finally {
            finish()
            try {
                @Suppress("DEPRECATION")
                overridePendingTransition(0, 0)
            } catch (_: Throwable) {
            }
            if (activeTrampolineClass === javaClass) {
                activeTrampolineClass = null
            }
        }
    }

    override fun onDestroy() {
        if (activeTrampolineClass === javaClass) {
            activeTrampolineClass = null
        }
        super.onDestroy()
    }

    companion object {
        internal const val FORWARD_FLAGS = Intent.FLAG_ACTIVITY_NEW_TASK or
            Intent.FLAG_ACTIVITY_SINGLE_TOP or
            Intent.FLAG_ACTIVITY_CLEAR_TOP or
            Intent.FLAG_ACTIVITY_REORDER_TO_FRONT or
            Intent.FLAG_ACTIVITY_NO_ANIMATION

        @Volatile
        private var activeTrampolineClass: Class<*>? = null

        /** Returns the transiently launching trampoline class while its `onCreate` handoff is executing. */
        @JvmStatic
        fun getActiveTrampolineClass(): Class<*>? = activeTrampolineClass

        @JvmStatic
        internal fun setActiveTrampolineClassForTest(clazz: Class<*>?) {
            activeTrampolineClass = clazz
        }

        /** Pure-JVM helper deciding whether an incoming action should be forwarded to [MainActivity]. */
        @JvmStatic
        internal fun shouldForwardAction(action: String?): Boolean =
            !action.isNullOrBlank() && action != Intent.ACTION_MAIN

        @JvmStatic
        internal fun buildForwardIntent(activity: Activity, incoming: Intent?): Intent {
            val forward = Intent(activity, MainActivity::class.java)
            forward.addFlags(FORWARD_FLAGS)
            if (incoming != null) {
                val action = incoming.action
                if (shouldForwardAction(action)) {
                    forward.action = action
                }
                val data = incoming.data
                if (data != null) {
                    forward.data = data
                }
                try {
                    val extras = incoming.extras
                    if (extras != null && !extras.isEmpty()) {
                        forward.putExtras(extras)
                    }
                } catch (_: Throwable) {
                }
            }
            return forward
        }
    }
}
