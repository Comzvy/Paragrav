package com.paragrav.net

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.util.Log
import java.net.Inet4Address
import java.net.Inet6Address
import java.net.InetAddress
import java.util.ArrayList
import java.util.Collections

/**
 * All visible DNS servers (active network first, then every other), IPv4
 * ordered before IPv6 and de-duplicated. Scoped IPv6 addresses are dropped.
 * Falls back to 1.1.1.1 / 8.8.8.8 / 9.9.9.9 / 1.0.0.1 when nothing is visible.
 */
object DnsCollector {

    private const val TAG = "DnsCollector"

    /**
     * Public DNS fallbacks when Android exposes no active link DNS servers.
     * The first three entries cover distinct providers (Cloudflare, Google, Quad9)
     * within POSIX/Go's 3-nameserver resolv.conf limit, followed by Cloudflare secondary.
     */
    @JvmField
    internal val FALLBACK_DNS_SERVERS: List<String> = Collections.unmodifiableList(
        listOf("1.1.1.1", "8.8.8.8", "9.9.9.9", "1.0.0.1")
    )

    @JvmStatic
    @Suppress("DEPRECATION")
    fun collectDnsServers(context: Context?): List<String> {
        val ipv4 = ArrayList<String>()
        val ipv6 = ArrayList<String>()
        if (context != null) {
            try {
                val cm = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
                if (cm != null) {
                    val active = cm.activeNetwork
                    if (active != null) {
                        addDns(ipv4, ipv6, cm.getLinkProperties(active))
                    }
                    val allNetworks = cm.allNetworks
                    if (allNetworks != null) {
                        for (network in allNetworks) {
                            addDns(ipv4, ipv6, cm.getLinkProperties(network))
                        }
                    }
                }
            } catch (e: SecurityException) {
                Log.w(TAG, "ACCESS_NETWORK_STATE missing; using fallback DNS", e)
            } catch (e: Exception) {
                Log.w(TAG, "DNS discovery failed", e)
            }
        }
        return finalizeServers(ipv4, ipv6)
    }

    private fun addDns(ipv4: MutableList<String>, ipv6: MutableList<String>, link: LinkProperties?) {
        if (link == null) {
            return
        }
        addDnsAddresses(ipv4, ipv6, link.dnsServers)
    }

    @JvmStatic
    internal fun addDnsAddresses(
        ipv4: MutableList<String>,
        ipv6: MutableList<String>,
        addresses: Iterable<InetAddress?>?
    ) {
        if (addresses == null) {
            return
        }
        for (addr in addresses) {
            if (addr == null) {
                continue
            }
            val ip = addr.hostAddress
            if (ip.isNullOrEmpty() || ip.indexOf('%') >= 0) {
                continue
            }
            if (addr is Inet4Address) {
                if (!ipv4.contains(ip)) {
                    ipv4.add(ip)
                }
            } else if (addr is Inet6Address) {
                if (!ipv6.contains(ip)) {
                    ipv6.add(ip)
                }
            }
        }
    }

    @JvmStatic
    internal fun finalizeServers(ipv4: List<String>, ipv6: List<String>): List<String> {
        val servers = ArrayList<String>(ipv4.size + ipv6.size)
        servers.addAll(ipv4)
        servers.addAll(ipv6)
        if (servers.isEmpty()) {
            servers.addAll(FALLBACK_DNS_SERVERS)
        }
        return servers
    }
}
