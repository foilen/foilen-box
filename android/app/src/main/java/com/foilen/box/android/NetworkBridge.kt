// TODO - Human verify
package com.foilen.box.android

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import mobile.NetworkBridge
import org.json.JSONArray
import org.json.JSONObject
import java.net.Inet4Address

/**
 * Reports the connected WiFi networks so the Go side can scope UDP broadcast
 * discovery to WiFi. Go cannot enumerate interfaces on Android (SELinux blocks
 * netlink), so this bridge is the only way to know the WiFi interface is up and
 * what its addresses are.
 */
class NetworkBridge(context: Context) : NetworkBridge {

	private val appContext = context.applicationContext

	// mobile.NetworkBridge

	override fun wifiLinkAddrs(): String {
		val cm = appContext.getSystemService(ConnectivityManager::class.java) ?: return "[]"
		val result = JSONArray()
		for (network in cm.allNetworks) {
			val caps = cm.getNetworkCapabilities(network) ?: continue
			if (!caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) continue
			val linkProperties = cm.getLinkProperties(network) ?: continue
			for (linkAddress in linkProperties.linkAddresses) {
				val address = linkAddress.address
				if (address !is Inet4Address || address.isLoopbackAddress) continue
				result.put(JSONObject().apply {
					put("ip", address.hostAddress)
					put("prefix", linkAddress.prefixLength)
				})
			}
		}
		return result.toString()
	}
}
