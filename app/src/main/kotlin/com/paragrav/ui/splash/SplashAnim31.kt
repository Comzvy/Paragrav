package com.paragrav.ui.splash

import android.app.Activity
import android.view.View
import android.view.animation.DecelerateInterpolator
import android.window.SplashScreen
import java.lang.reflect.InvocationHandler
import java.lang.reflect.Proxy

/**
 * Cross-fades the system splash icon out into the native splash overlay (API 31+).
 *
 * The bundled android.jar exposes the Android 12 preview callback signature
 * (`onSplashScreenExit(SplashScreenView)`); production devices ship
 * `onSplashScreenExit(SplashScreenViewProvider)`. A reflective proxy lets the
 * same build satisfy both, and every call is best-effort.
 *
 * Isolated so the API 31 types are only loaded when invoked.
 */
object SplashAnim31 {

    private const val DISMISSED_TAG = "agy.splash.dismissed"

    @JvmStatic
    internal fun markDismissed(splashView: View?, dismissed: Boolean) {
        splashView?.tag = if (dismissed) DISMISSED_TAG else null
    }

    @JvmStatic
    internal fun isDismissed(splashView: View?): Boolean =
        splashView != null && DISMISSED_TAG == splashView.tag

    @JvmStatic
    fun install(activity: Activity, dotSplash: View?) {
        try {
            val screen = activity.splashScreen ?: return
            val listenerClass = Class.forName(
                "android.window.SplashScreen\$OnExitAnimationListener",
            )
            val listener = Proxy.newProxyInstance(
                listenerClass.classLoader,
                arrayOf(listenerClass),
                InvocationHandler { _, method, args ->
                    if ("onSplashScreenExit" == method.name && args != null && args.size == 1) {
                        animateExit(args[0], dotSplash)
                    }
                    null
                },
            )
            screen.setOnExitAnimationListener(
                listener as SplashScreen.OnExitAnimationListener,
            )
        } catch (_: Throwable) {
            // SplashScreen is best-effort; never block startup on it.
        }
    }

    private fun animateExit(provider: Any?, dotSplash: View?) {
        try {
            var icon: View? = null
            if (provider != null) {
                icon = reflectView(provider, "getView")
                if (icon == null) {
                    icon = reflectView(provider, "getIconView")
                }
            }
            if (icon != null) {
                icon.animate()
                    .alpha(0f)
                    .scaleX(0.85f)
                    .scaleY(0.85f)
                    .setDuration(280L)
                    .setInterpolator(DecelerateInterpolator())
                    .withEndAction { reflectVoid(provider, "remove") }
                    .start()
            } else {
                reflectVoid(provider, "remove")
            }
            if (dotSplash != null &&
                dotSplash.visibility == View.VISIBLE &&
                !isDismissed(dotSplash)
            ) {
                dotSplash.alpha = 0f
                dotSplash.animate()
                    .alpha(1f)
                    .setDuration(280L)
                    .start()
            }
        } catch (_: Throwable) {
        }
    }

    private fun reflectView(target: Any?, method: String): View? {
        if (target == null) {
            return null
        }
        return try {
            target.javaClass.getMethod(method).invoke(target) as? View
        } catch (_: Throwable) {
            null
        }
    }

    private fun reflectVoid(target: Any?, method: String) {
        if (target == null) {
            return
        }
        try {
            target.javaClass.getMethod(method).invoke(target)
        } catch (_: Throwable) {
        }
    }
}
