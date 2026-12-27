package com.paragrav.core

import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherDarkActivity
import com.paragrav.ui.launcher.LauncherLightActivity
import org.junit.Test
import java.io.File

/**
 * Pure-JVM unit tests for [CoreServerService] daemon command execution
 * deadlock prevention (#27).
 */
class CoreServerServiceTest {

    private var passed = 0

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) {
            throw AssertionError("$label: expected true")
        }
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) {
            throw AssertionError("$label: expected false")
        }
        passed++
    }

    private fun isWindows(): Boolean =
        (System.getProperty("os.name") ?: "").lowercase(java.util.Locale.US).contains("win")

    private fun testConfigureDetachedIoAvoidsApi26RedirectOnLegacySdk() {
        val pb = ProcessBuilder("true")
        val redirected = CoreServerService.configureDetachedIo(pb)
        assertFalse(
            "API 24/25 unit-test stubs must not call ProcessBuilder.Redirect",
            redirected,
        )
    }

    private fun testRunDaemonCommandDrainsLargeOutputWithoutDeadlock() {
        val pb = if (isWindows()) {
            val line = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
            ProcessBuilder("cmd.exe", "/c", "for /L %i in (1,1,1200) do @(echo $line& echo $line 1>&2)")
        } else {
            val sh = if (File("/system/bin/sh").canExecute()) "/system/bin/sh" else "/bin/sh"
            val script = "i=0; line='0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'; " +
                "while [ \$i -lt 1200 ]; do echo \"\$line\"; echo \"\$line\" >&2; i=\$((i+1)); done"
            ProcessBuilder(sh, "-c", script)
        }
        val start = System.currentTimeMillis()
        val finished = CoreServerService.runDaemonCommand(pb, 8000L, "TestDaemonDrain")
        val elapsed = System.currentTimeMillis() - start
        assertTrue("daemon command writing >128KiB finished cleanly", finished)
        assertTrue("completed without pipe deadlock (elapsed=${elapsed}ms)", elapsed < 7500L)
    }

    private fun testRunDaemonCommandEnforcesTimeout() {
        val pb = if (isWindows()) {
            ProcessBuilder("ping", "-n", "6", "127.0.0.1")
        } else {
            val sh = if (File("/system/bin/sh").canExecute()) "/system/bin/sh" else "/bin/sh"
            ProcessBuilder(sh, "-c", "sleep 5")
        }
        val start = System.currentTimeMillis()
        val finished = CoreServerService.runDaemonCommand(pb, 250L, "TestDaemonTimeout")
        val elapsed = System.currentTimeMillis() - start
        assertFalse("slow daemon command times out", finished)
        assertTrue("timeout bounded (elapsed=${elapsed}ms)", elapsed < 3000L)
    }

    private fun testTaskRemovedLauncherIconSyncGuard() {
        assertTrue(
            "TASK_REMOVED_ICON_SYNC_DELAY_MS is positive",
            CoreServerService.TASK_REMOVED_ICON_SYNC_DELAY_MS > 0L,
        )
        assertTrue(
            "allows launcher icon sync on task removal when no MainActivity is live",
            CoreServerService.shouldSyncLauncherIconOnTaskRemoved(null),
        )
        assertFalse(
            "blocks launcher icon sync while LauncherDarkActivity is live",
            CoreServerService.shouldSyncLauncherIconOnTaskRemoved(LauncherDarkActivity::class.java),
        )
        assertFalse(
            "blocks launcher icon sync while LauncherLightActivity is live",
            CoreServerService.shouldSyncLauncherIconOnTaskRemoved(LauncherLightActivity::class.java),
        )
        assertFalse(
            "blocks launcher icon sync while MainActivity is live",
            CoreServerService.shouldSyncLauncherIconOnTaskRemoved(MainActivity::class.java),
        )

        // Background OS day/night config change guard: allowed when backgrounded with
        // MainActivity (or no activity) live, blocked when foregrounded or while the
        // target-to-disable launcher trampoline itself is transiently active.
        assertTrue(
            "allows config-change icon sync when backgrounded and MainActivity is live",
            CoreServerService.shouldSyncLauncherIconOnConfigChanged(
                isForegroundActive = false,
                liveLauncherClass = MainActivity::class.java,
                targetDark = false,
            ) && CoreServerService.shouldSyncLauncherIconOnConfigChanged(
                isForegroundActive = false,
                liveLauncherClass = MainActivity::class.java,
                targetDark = true,
            ),
        )
        assertTrue(
            "allows config-change icon sync when backgrounded and no Activity is live",
            CoreServerService.shouldSyncLauncherIconOnConfigChanged(
                isForegroundActive = false,
                liveLauncherClass = null,
                targetDark = false,
            ),
        )
        assertFalse(
            "blocks config-change icon sync while MainActivity is foregrounded",
            CoreServerService.shouldSyncLauncherIconOnConfigChanged(
                isForegroundActive = true,
                liveLauncherClass = MainActivity::class.java,
                targetDark = false,
            ),
        )
        assertFalse(
            "blocks config-change icon sync if LauncherDarkActivity trampoline is transiently live",
            CoreServerService.shouldSyncLauncherIconOnConfigChanged(
                isForegroundActive = false,
                liveLauncherClass = LauncherDarkActivity::class.java,
                targetDark = false,
            ),
        )
        assertFalse(
            "blocks config-change icon sync if LauncherLightActivity trampoline is transiently live",
            CoreServerService.shouldSyncLauncherIconOnConfigChanged(
                isForegroundActive = false,
                liveLauncherClass = LauncherLightActivity::class.java,
                targetDark = true,
            ),
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testConfigureDetachedIoAvoidsApi26RedirectOnLegacySdk()
        testRunDaemonCommandDrainsLargeOutputWithoutDeadlock()
        testRunDaemonCommandEnforcesTimeout()
        testTaskRemovedLauncherIconSyncGuard()
        println("CoreServerServiceTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            CoreServerServiceTest().runSuite()
        }
    }
}
