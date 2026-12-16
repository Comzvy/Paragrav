package com.paragrav.core

import com.paragrav.runtime.RuntimeConfig
import org.junit.Test
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.util.concurrent.atomic.AtomicInteger

/**
 * Pure-JVM unit tests for Paragrav's `+100` core HTTPS port default (`45257`),
 * dynamic free-port fallback in [CoreLauncher.resolveAvailableHttpsPort] when another
 * UID/app occupies `preferredPort`, reserved port-block avoidance (`45257..45272` and
 * `45157..45172`), and [CoreProcessSupervisor.confirmReadyProcessAlive] false-positive guard.
 */
class CorePortFallbackTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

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

    private fun testDefaultPortAndReservedBlocks() {
        assertEq("fallback https port is 45257", 45257, RuntimeConfig.FALLBACK_HTTPS_PORT)
        for (p in 45257..45272) {
            assertTrue("Paragrav block port $p is reserved", CoreLauncher.isReservedLoopbackPort(p))
        }
        for (p in 45157..45172) {
            assertTrue("Legacy block port $p is reserved", CoreLauncher.isReservedLoopbackPort(p))
        }
        assertFalse("port 45256 not reserved", CoreLauncher.isReservedLoopbackPort(45256))
        assertFalse("port 45273 not reserved", CoreLauncher.isReservedLoopbackPort(45273))
    }

    private fun testFreePreferredPortReturnedAndRemainsBindable() {
        val loopback = InetAddress.getByName("127.0.0.1")
        var freePort: Int
        while (true) {
            val probe = ServerSocket(0, 1, loopback)
            val candidate = probe.localPort
            probe.close()
            if (!CoreLauncher.isReservedLoopbackPort(candidate)) {
                freePort = candidate
                break
            }
        }

        val resolved = CoreLauncher.resolveAvailableHttpsPort(freePort)
        assertEq("free preferredPort returned unchanged", freePort, resolved)

        // Probe socket must have been closed cleanly so language_server can immediately bind it
        ServerSocket().use { verifyBind ->
            verifyBind.reuseAddress = false
            verifyBind.bind(InetSocketAddress("127.0.0.1", resolved), 1)
            assertEq("bound resolved preferredPort", freePort, verifyBind.localPort)
        }
    }

    private fun testOccupiedPreferredPortFallsBackToDistinctFreeLoopbackPort() {
        val loopback = InetAddress.getByName("127.0.0.1")
        ServerSocket().use { foreignOwner ->
            foreignOwner.reuseAddress = false
            foreignOwner.bind(InetSocketAddress(loopback, 0), 1)
            val occupiedPort = foreignOwner.localPort
            assertTrue("occupiedPort > 0", occupiedPort > 0)
            assertFalse("canBindLoopbackPort false while occupied", CoreLauncher.canBindLoopbackPort(occupiedPort))

            val fallbackPort = CoreLauncher.resolveAvailableHttpsPort(occupiedPort)
            assertTrue("fallbackPort in valid TCP range ($fallbackPort)", fallbackPort in 1..65535)
            assertTrue("fallbackPort differs from occupiedPort ($occupiedPort)", fallbackPort != occupiedPort)
            assertFalse(
                "fallbackPort avoids reserved blocks ($fallbackPort)",
                CoreLauncher.isReservedLoopbackPort(fallbackPort)
            )

            // Verify fallbackPort is immediately bindable on 127.0.0.1 while foreignOwner stays open
            ServerSocket().use { ourCoreBind ->
                ourCoreBind.reuseAddress = false
                ourCoreBind.bind(InetSocketAddress("127.0.0.1", fallbackPort), 1)
                assertEq("our core binds fallbackPort cleanly", fallbackPort, ourCoreBind.localPort)
            }
        }
    }

    private fun testReadyProbeConfirmAliveGuard() {
        val checks = AtomicInteger(0)
        val aliveOk = CoreProcessSupervisor.confirmReadyProcessAlive(15L) {
            checks.incrementAndGet()
            true
        }
        assertTrue("process still alive after confirmation delay -> ready=true", aliveOk)
        assertEq("alive callback invoked once", 1, checks.get())

        val diedOnBind = CoreProcessSupervisor.confirmReadyProcessAlive(15L) {
            checks.incrementAndGet()
            false
        }
        assertFalse("process died on EADDRINUSE during confirmation delay -> ready=false", diedOnBind)
        assertEq("alive callback invoked twice total", 2, checks.get())
    }

    @Test
    fun runSuite() {
        passed = 0
        testDefaultPortAndReservedBlocks()
        testFreePreferredPortReturnedAndRemainsBindable()
        testOccupiedPreferredPortFallsBackToDistinctFreeLoopbackPort()
        testReadyProbeConfirmAliveGuard()
        println("CorePortFallbackTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            CorePortFallbackTest().runSuite()
        }
    }
}
