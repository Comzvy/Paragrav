package com.paragrav.util

/** Human-readable exception text: message, else the simple class name. */
object ErrorText {

    @JvmStatic
    fun describe(e: Exception): String {
        val message = e.message
        return if (message.isNullOrEmpty()) e.javaClass.simpleName else message
    }
}
