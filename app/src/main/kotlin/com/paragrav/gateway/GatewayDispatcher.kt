package com.paragrav.gateway

import android.content.Context
import android.content.Intent
import com.paragrav.browser.AgentBrowserActivity
import com.paragrav.core.CoreServerService
import com.paragrav.gateway.handlers.BrowserHandler
import com.paragrav.gateway.handlers.ClipboardHandler
import com.paragrav.gateway.handlers.DeviceHandler
import com.paragrav.gateway.handlers.ExecHandler
import com.paragrav.gateway.handlers.NotificationHandler
import com.paragrav.gateway.handlers.PowerHandler
import com.paragrav.log.CommandHistory
import com.paragrav.log.CrashRecorder
import com.paragrav.log.LogRingBuffer
import org.json.JSONArray
import org.json.JSONObject

/**
 * Dispatches incoming JSON commands from the environment layer to specialized handlers.
 */
class GatewayDispatcher(context: Context, private val logBuffer: LogRingBuffer?) {

    private val context: Context = context.applicationContext ?: context
    private val notificationHandler = NotificationHandler(context)
    private val browserHandler = BrowserHandler(context)
    private val powerHandler = PowerHandler(context)
    private val clipboardHandler = ClipboardHandler(context)
    private val deviceHandler = DeviceHandler(context)
    private val commandHistory = CommandHistory()
    private val execHandler = ExecHandler(context, commandHistory, logBuffer)

    fun dispatch(command: String?, payload: JSONObject?): JSONObject {
        val req = payload ?: JSONObject()

        return when (command) {
            "notify" -> notificationHandler.handle(req)
            "open_url" -> browserHandler.handle(req)
            "wakelock" -> powerHandler.handle(req)
            "clipboard", "clipboard_set" -> clipboardHandler.handle(req)
            "system_info" -> deviceHandler.handleSystemInfo()
            "vibrate" -> deviceHandler.handleVibrate(req)
            "toast" -> deviceHandler.handleToast(req)
            "logs" -> {
                val logsResp = JSONObject()
                try {
                    val tail = req.optInt("tail", 50)
                    logsResp.put("ok", true)
                    logsResp.put(
                        "logs",
                        if (logBuffer != null) LogRingBuffer.toJsonArray(logBuffer.getRecent(tail)) else JSONArray(),
                    )
                } catch (_: Exception) {
                }
                logsResp
            }
            "exec" -> execHandler.handle(req)
            "commands" -> {
                val cmdResp = JSONObject()
                try {
                    val limit = req.optInt("limit", 20)
                    cmdResp.put("ok", true)
                    cmdResp.put("commands", CommandHistory.toJsonArray(commandHistory.getRecent(limit)))
                } catch (_: Exception) {
                }
                cmdResp
            }
            "command_get" -> {
                val singleResp = JSONObject()
                try {
                    val id = req.optString("id", "")
                    val rec = commandHistory.getById(id)
                    singleResp.put("ok", rec != null)
                    singleResp.put("command", rec?.toJson() ?: JSONObject.NULL)
                } catch (_: Exception) {
                }
                singleResp
            }
            "crash" -> {
                val crashResp = JSONObject()
                try {
                    val latest = CrashRecorder.getLatestCrash()
                    crashResp.put("ok", true)
                    crashResp.put("crash", latest ?: JSONObject.NULL)
                } catch (_: Exception) {
                }
                crashResp
            }
            "open_agent_browser" -> {
                val openResp = JSONObject()
                try {
                    val intent = Intent(context, AgentBrowserActivity::class.java)
                    intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    context.startActivity(intent)
                    openResp.put("ok", true)
                } catch (e: Exception) {
                    try {
                        openResp.put("ok", false)
                        openResp.put("error", e.message ?: "failed")
                    } catch (_: Exception) {
                    }
                }
                openResp
            }
            "browser_status" -> {
                val statusResp = JSONObject()
                try {
                    val router = CoreServerService.getBrowserCdpRouter()
                    statusResp.put("ok", router != null)
                    statusResp.put("cdp_port", router?.getPort() ?: -1)
                    statusResp.put("mode", router?.getActiveMode() ?: "stopped")
                } catch (_: Exception) {
                }
                statusResp
            }
            else -> {
                val err = JSONObject()
                try {
                    err.put("ok", false)
                    err.put("error", "unknown command: $command")
                } catch (_: Exception) {
                }
                err
            }
        }
    }

    fun getCommandHistory(): CommandHistory = commandHistory

    fun releaseResources() {
        powerHandler.releaseAll()
    }
}
