package com.paragrav.net

import org.junit.Test
import java.net.InetAddress
import java.util.ArrayList

/**
 * Pure-JVM unit tests for [DnsCollector]: fallback DNS servers (no Yandex
 * `77.88.8.8`), IPv4-before-IPv6 ordering, deduplication, and scoped IPv6 filtering.
 */
class DnsCollectorTest {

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

    private fun testFallbackExcludesYandexAndIncludesCloudflareGoogleQuad9() {
        val fallback = DnsCollector.collectDnsServers(null)
        assertFalse("fallback must not contain Yandex 77.88.8.8", fallback.contains("77.88.8.8"))
        assertTrue("fallback contains 1.1.1.1", fallback.contains("1.1.1.1"))
        assertTrue("fallback contains 8.8.8.8", fallback.contains("8.8.8.8"))
        assertTrue("fallback contains 9.9.9.9", fallback.contains("9.9.9.9"))
        assertTrue("fallback contains 1.0.0.1", fallback.contains("1.0.0.1"))
        assertEq("fallback exact order", listOf("1.1.1.1", "8.8.8.8", "9.9.9.9", "1.0.0.1"), fallback)

        val emptyFinalized = DnsCollector.finalizeServers(emptyList(), emptyList())
        assertEq("finalizeServers empty uses fallback", DnsCollector.FALLBACK_DNS_SERVERS, emptyFinalized)
        assertFalse("finalizeServers returns mutable copy", emptyFinalized === DnsCollector.FALLBACK_DNS_SERVERS)
    }

    @Throws(Exception::class)
    private fun testOrderingDedupAndScopedIpv6Filtering() {
        val ipv4 = ArrayList<String>()
        val ipv6 = ArrayList<String>()

        val v6Primary = InetAddress.getByName("2606:4700:4700::1111")
        val v4Active = InetAddress.getByName("192.168.1.1")
        val v4Dup = InetAddress.getByName("192.168.1.1")
        val v4Secondary = InetAddress.getByName("10.0.0.1")
        val v6Dup = InetAddress.getByName("2606:4700:4700::1111")
        val v6Scoped = InetAddress.getByName("fe80::1%1")

        DnsCollector.addDnsAddresses(ipv4, ipv6, listOf(null, v6Primary, v4Active, v6Scoped))
        DnsCollector.addDnsAddresses(ipv4, ipv6, listOf(v4Dup, v4Secondary, v6Dup))
        DnsCollector.addDnsAddresses(ipv4, ipv6, null)

        val servers = DnsCollector.finalizeServers(ipv4, ipv6)
        assertEq("server count", 3, servers.size)
        assertEq("first is active IPv4", "192.168.1.1", servers[0])
        assertEq("second is secondary IPv4", "10.0.0.1", servers[1])
        assertEq("third is unscoped IPv6", v6Primary.hostAddress, servers[2])
        for (ip in servers) {
            assertFalse("scoped IPv6 dropped: $ip", ip.indexOf('%') >= 0)
        }
    }

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        passed = 0
        testFallbackExcludesYandexAndIncludesCloudflareGoogleQuad9()
        testOrderingDedupAndScopedIpv6Filtering()
        println("DnsCollectorTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            DnsCollectorTest().runSuite()
        }
    }
}
