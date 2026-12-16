package com.paragrav.ui.download

import android.content.pm.PackageManager
import android.os.Build
import org.junit.Test
import java.io.File
import java.util.ArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Pure-JVM + JUnit 4 unit tests for [FileDownloader] Android 11+ permission decision
 * logic, synchronized FIFO pending download task queue, and APK auto-open suppression.
 */
class FileDownloaderTest {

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

    private fun testStoragePermissionSdkDecision() {
        // Pre-Marshmallow (< API 23): install-time permission always granted
        assertTrue(
            "API 21 granted without runtime flags",
            FileDownloader.isStoragePermissionGrantedForSdk(21, false, false),
        )

        // Android 6..10 (API 23..29): checks WRITE_EXTERNAL_STORAGE
        assertFalse(
            "API 23 denied without WRITE_EXTERNAL_STORAGE",
            FileDownloader.isStoragePermissionGrantedForSdk(Build.VERSION_CODES.M, false, false),
        )
        assertFalse(
            "API 29 denied when only manager flag true",
            FileDownloader.isStoragePermissionGrantedForSdk(29, true, false),
        )
        assertTrue(
            "API 28 granted with WRITE_EXTERNAL_STORAGE",
            FileDownloader.isStoragePermissionGrantedForSdk(28, false, true),
        )
        assertTrue(
            "API 29 granted with WRITE_EXTERNAL_STORAGE",
            FileDownloader.isStoragePermissionGrantedForSdk(29, false, true),
        )

        // Android 11+ (API 30+): checks Environment.isExternalStorageManager(), NOT WRITE_EXTERNAL_STORAGE
        assertTrue(
            "API 30 granted when All Files Access granted (WRITE_EXTERNAL_STORAGE denied)",
            FileDownloader.isStoragePermissionGrantedForSdk(Build.VERSION_CODES.R, true, false),
        )
        assertTrue(
            "API 33 granted when All Files Access granted (WRITE_EXTERNAL_STORAGE denied)",
            FileDownloader.isStoragePermissionGrantedForSdk(33, true, false),
        )
        assertTrue(
            "API 34 granted when All Files Access granted (WRITE_EXTERNAL_STORAGE denied)",
            FileDownloader.isStoragePermissionGrantedForSdk(34, true, false),
        )
        assertFalse(
            "API 30 denied when All Files Access missing even if legacy flag true",
            FileDownloader.isStoragePermissionGrantedForSdk(Build.VERSION_CODES.R, false, true),
        )
        assertFalse(
            "API 34 denied when All Files Access missing",
            FileDownloader.isStoragePermissionGrantedForSdk(34, false, false),
        )

        // Runtime permission result helper
        assertFalse("null grantResults denied", FileDownloader.isPermissionResultGranted(null))
        assertFalse("empty grantResults denied", FileDownloader.isPermissionResultGranted(IntArray(0)))
        assertFalse(
            "PERMISSION_DENIED rejected",
            FileDownloader.isPermissionResultGranted(intArrayOf(PackageManager.PERMISSION_DENIED)),
        )
        assertTrue(
            "PERMISSION_GRANTED accepted",
            FileDownloader.isPermissionResultGranted(intArrayOf(PackageManager.PERMISSION_GRANTED)),
        )
    }

    private fun testPendingQueueFifoAndNoOverwrite() {
        FileDownloader.clearPendingTasks()
        assertEq("queue starts empty", 0, FileDownloader.pendingTaskCount())

        // Null tasks are safely ignored
        FileDownloader.enqueuePendingTask(null)
        assertEq("null enqueue ignored", 0, FileDownloader.pendingTaskCount())

        val t1 = FileDownloader.DownloadTask(
            "https://example.com/a.zip", "UA", "attachment; filename=a.zip", "application/zip", 10L, null,
        )
        val t2 = FileDownloader.DownloadTask(
            "https://example.com/b.png", "UA", "attachment; filename=b.png", "image/png", 20L, null,
        )
        val t3 = FileDownloader.DownloadTask(
            null, null, "blob.txt", "text/plain", 0L, "aGVsbG8=",
        )

        FileDownloader.enqueuePendingTask(t1)
        FileDownloader.enqueuePendingTask(t2)
        FileDownloader.enqueuePendingTask(t3)
        assertEq("all 3 queued without overwrite", 3, FileDownloader.pendingTaskCount())

        val drained = FileDownloader.drainPendingTasks()
        assertEq("drained count", 3, drained.size)
        assertEq("FIFO #1", "https://example.com/a.zip", drained[0].url)
        assertEq("FIFO #2", "https://example.com/b.png", drained[1].url)
        assertEq("FIFO #3 blob", "aGVsbG8=", drained[2].base64Data)
        assertEq("queue empty after drain", 0, FileDownloader.pendingTaskCount())
        assertEq("second drain returns empty", 0, FileDownloader.drainPendingTasks().size)

        // Denial clears all queued tasks
        FileDownloader.enqueuePendingTask(t1)
        FileDownloader.enqueuePendingTask(t2)
        assertEq("2 queued before clear", 2, FileDownloader.pendingTaskCount())
        FileDownloader.clearPendingTasks()
        assertEq("queue empty after clear", 0, FileDownloader.pendingTaskCount())

        // Concurrent enqueue from multiple threads loses zero tasks
        val threads = 4
        val perThread = 15
        val startGate = CountDownLatch(1)
        val doneGate = CountDownLatch(threads)
        val workers = ArrayList<Thread>()
        for (th in 0 until threads) {
            val id = th
            val worker = Thread {
                try {
                    startGate.await(3, TimeUnit.SECONDS)
                    for (i in 0 until perThread) {
                        FileDownloader.enqueuePendingTask(
                            FileDownloader.DownloadTask(
                                "https://example.com/${id}_$i", null, null, null, i.toLong(), null,
                            ),
                        )
                    }
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                } finally {
                    doneGate.countDown()
                }
            }
            workers.add(worker)
            worker.start()
        }
        startGate.countDown()
        assertTrue("concurrent enqueue threads finished", doneGate.await(5, TimeUnit.SECONDS))
        val concurrentDrained = FileDownloader.drainPendingTasks()
        assertEq("no tasks lost under concurrent enqueue", threads * perThread, concurrentDrained.size)
        assertEq("queue empty after concurrent drain", 0, FileDownloader.pendingTaskCount())
    }

    private fun testApkAutoOpenBlocked() {
        assertFalse(
            "null file never auto-opened",
            FileDownloader.shouldAutoOpenDownloadedFile(null, "text/plain"),
        )
        assertFalse(
            ".apk never auto-opened (octet-stream)",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/update.apk"), "application/octet-stream",
            ),
        )
        assertFalse(
            ".APK uppercase never auto-opened (null mime)",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/RELEASE.APK"), null,
            ),
        )
        assertFalse(
            ".apks never auto-opened",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/bundle.apks"), "application/octet-stream",
            ),
        )
        assertFalse(
            ".xapk never auto-opened",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/bundle.xapk"), "application/octet-stream",
            ),
        )
        assertFalse(
            "package-archive MIME never auto-opened even with .bin extension",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/payload.bin"),
                "application/vnd.android.package-archive",
            ),
        )
        assertFalse(
            "package-archive MIME with charset never auto-opened",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/payload.bin"),
                "application/vnd.android.package-archive; charset=binary",
            ),
        )

        // Non-APK files still auto-open normally
        assertTrue(
            ".pdf auto-opens",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/report.pdf"), "application/pdf",
            ),
        )
        assertTrue(
            ".png auto-opens",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/photo.png"), "image/png",
            ),
        )
        assertTrue(
            ".zip auto-opens",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/archive.zip"), "application/zip",
            ),
        )
        assertTrue(
            ".txt auto-opens",
            FileDownloader.shouldAutoOpenDownloadedFile(
                File("/sdcard/Download/notes.txt"), "text/plain",
            ),
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testStoragePermissionSdkDecision()
        testPendingQueueFifoAndNoOverwrite()
        testApkAutoOpenBlocked()
        println("FileDownloaderTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            FileDownloaderTest().runSuite()
        }
    }
}
