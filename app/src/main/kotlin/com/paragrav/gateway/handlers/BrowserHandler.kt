package com.paragrav.gateway.handlers

import android.content.Context
import android.util.Log
import com.paragrav.util.UriDispatcher
import org.json.JSONObject

/**
 * Dispatches URLs to Chrome Custom Tabs or external system browsers.
 */
class BrowserHandler(context: Context) {

    private val context: Context = context.applicationContext ?: context

    fun handle(payload: JSONObject): JSONObject {
        val resp = JSONObject()
        try {
            val url = payload.optString("url", "").trim()
            if (url.isEmpty()) {
                resp.put("ok", false)
                resp.put("error", "missing or empty 'url'")
                return resp
            }

            val ok = UriDispatcher.open(context, url)
            resp.put("ok", ok)
            resp.put("url", url)
        } catch (e: Exception) {
            Log.w(TAG, "failed to open url: ${e.message}")
            try {
                resp.put("ok", false)
                resp.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return resp
    }

    companion object {
        private const val TAG = "BrowserHandler"
    }
}
