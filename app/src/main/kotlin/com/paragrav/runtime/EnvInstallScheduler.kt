package com.paragrav.runtime

import android.util.Log
import com.paragrav.install.EnvBundleManifest
import com.paragrav.install.EnvInstaller
import com.paragrav.install.SeedPackageInstaller
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Phase 2: extract the bionic toolchain and regenerate runtime/bin bridges on a
 * daemon thread, in parallel with core startup. Best-effort; a failed attempt
 * clears the guard so a later retry can run again.
 */
object EnvInstallScheduler {

    private const val TAG = "EnvInstallScheduler"

    @JvmStatic
    fun schedule(rm: RuntimeManager, started: AtomicBoolean) {
        if (!started.compareAndSet(false, true)) {
            Log.i(TAG, "env install already started; skipping duplicate")
            return
        }
        val thread = Thread({
            try {
                val preSync = OverlaySync.syncIfNeeded(rm.appContext())
                val fresh = EnvInstaller.install(rm.appContext())
                val postSync = if (fresh) OverlaySync.syncIfNeeded(rm.appContext()) else OverlaySync.SyncResult.NO_OP
                val manifest = EnvBundleManifest.load(rm.appContext().assets)
                val seeded = SeedPackageInstaller.installDefaults(
                    rm.appContext(),
                    EnvInstaller.prefix(rm.appContext()),
                    manifest.seedPackages
                )
                // The core is glibc and must not inherit bionic's LD_* vars,
                // so bridges set the bionic env for each child only. Seeded
                // packages can add commands, so refresh the bridge inventory after them.
                ShellBridgeInstaller.install(rm, fresh || seeded || preSync.changed || postSync.changed)
                Log.i(
                    TAG,
                    "env ready; bundle=${manifest.bundleId} seeded=$seeded; runtime/bin bridges refreshed"
                )
            } catch (e: Throwable) {
                started.set(false)
                val reason = e.message ?: e.javaClass.simpleName
                Log.e(TAG, "env install failed; core continues without bionic tools: $reason", e)
            }
        }, "EnvInstallThread")
        thread.isDaemon = true
        thread.start()
    }
}
