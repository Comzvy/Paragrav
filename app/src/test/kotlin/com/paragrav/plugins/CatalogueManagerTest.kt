package com.paragrav.plugins

import com.paragrav.util.Sha256
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import org.junit.Test
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.LinkOption
import java.nio.file.Path
import java.nio.file.Paths
import java.nio.file.attribute.PosixFilePermission
import java.util.Comparator
import java.util.Locale
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream

/**
 * Pure-JVM unit tests for [CatalogueManager] security hardening (#27):
 * pinned RTK release + SHA-256 verification, HTTPS allowlisted catalogue URL validation,
 * bounded zip-bomb & traversal extraction, symlink-safe recursive delete, and
 * deadlock-free process output draining.
 */
class CatalogueManagerTest {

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

    @Throws(IOException::class)
    private fun createTempRoot(): Path {
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            System.getenv("PREFIX")?.let { "$it/tmp" },
            "/tmp"
        )
        for (c in candidates) {
            if (!c.isNullOrEmpty()) {
                val p = Paths.get(c)
                if (Files.isDirectory(p) && Files.isWritable(p)) {
                    return Files.createTempDirectory(p, "agy-catalogue-test-")
                }
            }
        }
        val fallback = Paths.get(System.getProperty("user.dir", "."), ".tmp-test")
        Files.createDirectories(fallback)
        return Files.createTempDirectory(fallback, "agy-catalogue-test-")
    }

    @Throws(IOException::class)
    private fun deleteTree(root: Path?) {
        if (root == null || !Files.exists(root, LinkOption.NOFOLLOW_LINKS)) {
            return
        }
        Files.walk(root).use { stream ->
            stream.sorted(Comparator.reverseOrder()).forEach { p ->
                try {
                    Files.deleteIfExists(p)
                } catch (_: IOException) {
                }
            }
        }
    }

    @Throws(Exception::class)
    private fun testPinnedRtkReleaseAndSha256() {
        assertFalse(
            "RTK URL does not use floating releases/latest",
            CatalogueManager.RTK_RELEASE_TAR_GZ.contains("/releases/latest/")
        )
        assertTrue(
            "RTK URL contains pinned version",
            CatalogueManager.RTK_RELEASE_TAR_GZ.contains("/releases/download/${CatalogueManager.RTK_VERSION}/")
        )
        assertTrue(
            "RTK SHA-256 is 64-char lowercase hex",
            CatalogueManager.RTK_RELEASE_SHA256.matches(Regex("^[0-9a-f]{64}\$"))
        )
        // Verify pinned URL itself passes download allowlist
        CatalogueManager.validateDownloadUrl(CatalogueManager.RTK_RELEASE_TAR_GZ)
        passed++

        val root = createTempRoot()
        try {
            val sample = root.resolve("sample.tar.gz").toFile()
            val payload = "rtk-test-payload".toByteArray(StandardCharsets.UTF_8)
            Files.write(sample.toPath(), payload)
            val expectedSha = Sha256.of(sample)

            // Matching digest passes
            CatalogueManager.verifyFileSha256(sample, expectedSha, "RTK test")
            assertTrue("verified file kept on match", sample.isFile)

            // Mismatched digest fails closed and deletes tampered file
            var threw = false
            try {
                CatalogueManager.verifyFileSha256(
                    sample,
                    "0000000000000000000000000000000000000000000000000000000000000000",
                    "RTK test"
                )
            } catch (expected: IOException) {
                threw = true
                assertTrue("mismatch mentions SHA-256", expected.message?.contains("SHA-256") == true)
            }
            assertTrue("mismatched digest throws IOException", threw)
            assertFalse("tampered file deleted on mismatch", sample.exists())

            // Invalid expected checksum fails closed
            Files.write(sample.toPath(), payload)
            var threwInvalid = false
            try {
                CatalogueManager.verifyFileSha256(sample, "not-a-sha", "RTK test")
            } catch (_: IOException) {
                threwInvalid = true
            }
            assertTrue("invalid expected checksum rejected", threwInvalid)
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testDownloadUrlValidation() {
        // Valid GitHub repo URLs & trusted HTTPS zip hosts
        assertEq(
            "resolve .git URL",
            "https://github.com/rtk-ai/rtk/archive/HEAD.zip",
            CatalogueManager.resolveGitHubArchiveUrl("https://github.com/rtk-ai/rtk.git")
        )
        assertEq(
            "resolve ssh URL",
            "https://github.com/obra/superpowers/archive/HEAD.zip",
            CatalogueManager.resolveGitHubArchiveUrl("git@github.com:obra/superpowers.git")
        )
        assertEq(
            "resolve http github upgraded to https",
            "https://github.com/pbakaus/impeccable/archive/HEAD.zip",
            CatalogueManager.resolveGitHubArchiveUrl("http://github.com/pbakaus/impeccable")
        )

        val allowedZipUrls = arrayOf(
            "https://github.com/rtk-ai/rtk/archive/HEAD.zip",
            "https://codeload.github.com/rtk-ai/rtk/zip/refs/heads/main.zip",
            "https://raw.githubusercontent.com/org/repo/main/plugin.zip",
            "https://objects.githubusercontent.com/github-production-release-asset/1/asset.zip",
            "https://release-assets.githubusercontent.com/github-production-release-asset/1/asset.zip"
        )
        for (ok in allowedZipUrls) {
            assertEq("allow trusted zip URL $ok", ok, CatalogueManager.resolveGitHubArchiveUrl(ok))
        }

        // Rejected unsafe URLs
        val rejectedUrls = arrayOf(
            "",
            "   ",
            "http://github.com/org/repo/archive/HEAD.zip",
            "http://127.0.0.1:45260/evil.zip",
            "file:///etc/passwd#.zip",
            "ftp://github.com/org/repo/a.zip",
            "https://evil.example.com/plugin.zip",
            "https://github.com.evil.com/org/repo/a.zip",
            "https://user:pass@github.com/org/repo/a.zip",
            "https://github.com:8443/org/repo/a.zip",
            "https://github.com/org/repo/../../secret.zip",
            "https://github.com/org/repo/%2e%2e/secret.zip",
            "https://github.com/org/repo/%2e%2E/secret.zip",
            "https://github.com/org/repo/%2E%2e/secret.zip",
            "https://github.com/org/repo/.%2e/secret.zip",
            "https://github.com/org/repo/%2e./secret.zip",
            "https://github.com/org/repo/%5csecret.zip",
            "https://github.com/org/repo/%5Csecret.zip",
            "https://github.com/../etc/passwd",
            "https://github.com/org/repo\n.zip"
        )
        for (bad in rejectedUrls) {
            var threw = false
            try {
                CatalogueManager.resolveGitHubArchiveUrl(bad)
            } catch (_: IOException) {
                threw = true
            }
            assertTrue("reject unsafe catalogue URL <$bad>", threw)
        }
    }

    @Throws(IOException::class)
    private fun writeZip(path: Path, entries: Array<Array<String>>): File {
        ZipOutputStream(FileOutputStream(path.toFile())).use { zos ->
            for (kv in entries) {
                zos.putNextEntry(ZipEntry(kv[0]))
                if (!kv[0].endsWith("/")) {
                    zos.write(kv[1].toByteArray(StandardCharsets.UTF_8))
                }
                zos.closeEntry()
            }
        }
        return path.toFile()
    }

    @Throws(Exception::class)
    private fun testUnzipBoundsAndTraversalProtection() {
        val root = createTempRoot()
        try {
            // 1. Valid archive succeeds
            val okZip = writeZip(
                root.resolve("ok.zip"),
                arrayOf(
                    arrayOf("repo-main/", ""),
                    arrayOf("repo-main/SKILL.md", "# Test Skill\n")
                )
            )
            val okOut = root.resolve("ok-out").toFile()
            CatalogueManager.unzipSafely(okZip, okOut, 1024L * 1024L, 32)
            assertTrue("valid zip extracted", File(okOut, "repo-main/SKILL.md").isFile)

            // 2. Zip-bomb exceeding max uncompressed bytes is rejected
            val zeros = ByteArray(4096)
            val bombZip = root.resolve("bomb-size.zip").toFile()
            ZipOutputStream(FileOutputStream(bombZip)).use { zos ->
                zos.putNextEntry(ZipEntry("repo-main/big.bin"))
                for (i in 0 until 4) {
                    zos.write(zeros) // 16 KiB uncompressed
                }
                zos.closeEntry()
            }
            var threwSize = false
            try {
                CatalogueManager.unzipSafely(bombZip, root.resolve("bomb-size-out").toFile(), 8192L, 32)
            } catch (expected: IOException) {
                threwSize = true
                assertTrue(
                    "size cap message mentions uncompressed size",
                    expected.message?.contains("uncompressed size") == true
                )
            }
            assertTrue("zip-bomb exceeding byte cap rejected", threwSize)

            // 3. Zip exceeding max entry count is rejected
            val manyZip = root.resolve("many.zip").toFile()
            ZipOutputStream(FileOutputStream(manyZip)).use { zos ->
                for (i in 0 until 12) {
                    zos.putNextEntry(ZipEntry("repo-main/f$i.txt"))
                    zos.write("x".toByteArray(StandardCharsets.UTF_8))
                    zos.closeEntry()
                }
            }
            var threwCount = false
            try {
                CatalogueManager.unzipSafely(manyZip, root.resolve("many-out").toFile(), 1024L * 1024L, 10)
            } catch (expected: IOException) {
                threwCount = true
                assertTrue(
                    "entry cap message mentions entry count",
                    expected.message?.contains("entry count") == true
                )
            }
            assertTrue("zip exceeding entry cap rejected", threwCount)

            // 4. Zip slip ../ and backslash traversal rejected
            val badNames = arrayOf("../escape.txt", "a/../../escape.txt", "..\\escape.txt", "/etc/evil.txt")
            for (i in badNames.indices) {
                val badZip = writeZip(
                    root.resolve("bad-$i.zip"),
                    arrayOf(arrayOf(badNames[i], "pwned"))
                )
                var threwTraversal = false
                try {
                    CatalogueManager.unzipSafely(
                        badZip,
                        root.resolve("bad-out-$i").toFile(),
                        1024L * 1024L,
                        32
                    )
                } catch (_: IOException) {
                    threwTraversal = true
                }
                assertTrue("zip traversal rejected: ${badNames[i]}", threwTraversal)
            }

            // 5. Pre-existing symlink inside extract dir pointing outside is blocked
            val outside = root.resolve("outside-target")
            Files.createDirectories(outside)
            val symExtract = root.resolve("sym-extract")
            Files.createDirectories(symExtract)
            val symlinksSupported = try {
                Files.createSymbolicLink(symExtract.resolve("sub"), outside)
                true
            } catch (_: UnsupportedOperationException) {
                false
            } catch (_: java.nio.file.FileSystemException) {
                false
            }
            if (symlinksSupported) {
                val symZip = writeZip(
                    root.resolve("sym.zip"),
                    arrayOf(arrayOf("sub/pwn.txt", "escape"))
                )
                var threwSym = false
                try {
                    CatalogueManager.unzipSafely(symZip, symExtract.toFile(), 1024L * 1024L, 32)
                } catch (_: IOException) {
                    threwSym = true
                }
                assertTrue("symlink escape during unzip rejected", threwSym)
                assertFalse("outside dir untouched on symlink escape", Files.exists(outside.resolve("pwn.txt")))
            }
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testDeleteRecursiveIsSymlinkSafe() {
        val root = createTempRoot()
        try {
            val outside = root.resolve("outside-keep")
            Files.createDirectories(outside)
            val sentinel = outside.resolve("keep.txt")
            Files.write(sentinel, "safe".toByteArray(StandardCharsets.UTF_8))

            val pluginDir = root.resolve("plugin-to-delete")
            Files.createDirectories(pluginDir)
            Files.write(pluginDir.resolve("a.txt"), "delete-me".toByteArray(StandardCharsets.UTF_8))
            val dirLink = pluginDir.resolve("link-to-outside")
            val danglingLink = pluginDir.resolve("dangling")
            val symlinksSupported = try {
                Files.createSymbolicLink(dirLink, outside)
                Files.createSymbolicLink(danglingLink, root.resolve("missing-target"))
                true
            } catch (_: UnsupportedOperationException) {
                false
            } catch (_: java.nio.file.FileSystemException) {
                false
            }

            CatalogueManager.deleteRecursive(pluginDir.toFile())

            assertFalse("plugin dir deleted", Files.exists(pluginDir, LinkOption.NOFOLLOW_LINKS))
            if (symlinksSupported) {
                assertFalse("symlink unlinked", Files.exists(dirLink, LinkOption.NOFOLLOW_LINKS))
                assertFalse("dangling symlink unlinked", Files.exists(danglingLink, LinkOption.NOFOLLOW_LINKS))
            }
            assertTrue("outside dir preserved", Files.isDirectory(outside))
            assertTrue("outside sentinel preserved", Files.isRegularFile(sentinel))
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testRunBoundedWithDrainPrevents64kDeadlock() {
        val isWin = (System.getProperty("os.name") ?: "").lowercase(Locale.US).contains("win")
        val pb = if (isWin) {
            val line = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
            ProcessBuilder("cmd.exe", "/c", "for /L %i in (1,1,1200) do @(echo $line& echo $line 1>&2)")
        } else {
            val sh = if (File("/system/bin/sh").canExecute()) "/system/bin/sh" else "/bin/sh"
            // Emit > 128 KiB across stdout and stderr (2x Linux 64 KiB pipe buffer)
            val script =
                "i=0; line='0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'; " +
                    "while [ \$i -lt 1200 ]; do echo \"\$line\"; echo \"\$line\" >&2; i=\$((i+1)); done"
            ProcessBuilder(sh, "-c", script)
        }
        val start = System.currentTimeMillis()
        val finished = CatalogueManager.runBoundedWithDrain(pb, 8000L, "TestRtkDrain")
        val elapsed = System.currentTimeMillis() - start
        assertTrue("process writing >128KiB stdout+stderr finished without pipe deadlock", finished)
        assertTrue("completed well before timeout (elapsed=${elapsed}ms)", elapsed < 7500L)
    }

    private fun testYamlMultilineFrontmatterAndTags() {
        // 1. Folded multiline description: >- with trailing keys & body
        val foldedMd = "\uFEFF---\n" +
            "name: firebase-firestore\n" +
            "description: >-\n" +
            "  Design Firestore collections, indexes, and\n" +
            "  security rules for scalable mobile apps.\n" +
            "disable-slash-command: true\n" +
            "category: Data & Databases\n" +
            "tags: [firestore, \"nosql\", 'firebase']\n" +
            "keywords: database, schema\n" +
            "---\n" +
            "\n" +
            "# Body\n" +
            "description: should-not-overwrite\n"
        val fm1 = CatalogueManager.parseSkillFrontmatter(foldedMd)
        assertEq("folded name", "firebase-firestore", fm1.name)
        assertEq(
            "folded description",
            "Design Firestore collections, indexes, and security rules for scalable mobile apps.",
            fm1.description
        )
        assertEq("explicit category", "Data & Databases", fm1.category)
        assertEq("merged tags+keywords count", 5, fm1.tags.size)
        assertEq("tag 0", "firestore", fm1.tags[0])
        assertEq("tag 1", "nosql", fm1.tags[1])
        assertEq("tag 4", "schema", fm1.tags[4])

        // 2. Literal multiline description: | preserving line breaks + block sequence tags
        val literalMd = "---\n" +
            "name: audit-context-building\n" +
            "description: |\n" +
            "  Line one of literal description.\n" +
            "  Line two with details.\n" +
            "tags:\n" +
            "  - security\n" +
            "  - \"audit\"\n" +
            "  - owasp\n" +
            "---\n"
        val fm2 = CatalogueManager.parseSkillFrontmatter(literalMd)
        assertEq("literal name", "audit-context-building", fm2.name)
        assertEq(
            "literal description",
            "Line one of literal description.\nLine two with details.",
            fm2.description
        )
        assertEq("block sequence tags", listOf("security", "audit", "owasp"), fm2.tags)

        // 3. Plain multiline continuation + nested metadata category & tags
        val plainContMd = "---\n" +
            "name: cloudflare-workers\n" +
            "description: Build edge workers\n" +
            "  with durable objects.\n" +
            "metadata:\n" +
            "  category: cloud\n" +
            "  tags:\n" +
            "    - workers\n" +
            "    - serverless\n" +
            "---\n"
        val fm3 = CatalogueManager.parseSkillFrontmatter(plainContMd)
        assertEq(
            "plain continuation description",
            "Build edge workers with durable objects.",
            fm3.description
        )
        assertEq("nested metadata category", "cloud", fm3.category)
        assertEq("nested metadata tags", listOf("workers", "serverless"), fm3.tags)

        // 4. Folded multi-paragraph with blank line
        val multiParaMd = "---\n" +
            "name: demo\n" +
            "description: >\n" +
            "  Para one line one\n" +
            "  para one line two.\n" +
            "\n" +
            "  Para two.\n" +
            "---\n"
        val fm4 = CatalogueManager.parseSkillFrontmatter(multiParaMd)
        assertEq(
            "multi-paragraph folded",
            "Para one line one para one line two.\nPara two.",
            fm4.description
        )

        // 5. Missing frontmatter returns empty safely
        val fm5 = CatalogueManager.parseSkillFrontmatter("# Just markdown\n")
        assertEq("no frontmatter name empty", "", fm5.name)
        assertEq("no frontmatter desc empty", "", fm5.description)
    }

    private fun testDetectCategoryAllCanonicalAndEdgeCases() {
        // Explicit aliases normalize to exact canonical names
        assertEq(
            "alias ui & visual", "UI & Design",
            CatalogueManager.detectCategory("UI & Visual", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias accessibility", "UI & Design",
            CatalogueManager.detectCategory("accessibility", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias quality & filter", "Quality & Review",
            CatalogueManager.detectCategory("Quality & Filter", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias development", "Developer Tools",
            CatalogueManager.detectCategory("development", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias engineering", "Developer Tools",
            CatalogueManager.detectCategory("Engineering", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias data", "Data & Databases",
            CatalogueManager.detectCategory("data", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias performance", "Optimization",
            CatalogueManager.detectCategory("performance", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias testing", "Testing & QA",
            CatalogueManager.detectCategory("testing", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias system guide", "System",
            CatalogueManager.detectCategory("System Guide", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "alias copywriting", "Documentation",
            CatalogueManager.detectCategory("copywriting", "x", null, null, null, null, null, null, null, null, null)
        )

        // Generic placeholders are ignored and fall through to keyword scoring
        val generics = arrayOf(
            "", "custom", "installed", "plugin", "skill", "Plugin Skill",
            "built-in", "builtin", "other", "misc", "default", "uncategorized"
        )
        for (g in generics) {
            assertEq(
                "generic placeholder ignored: $g", "Security",
                CatalogueManager.detectCategory(
                    g, "semgrep-audit", null, null, null,
                    null, null, null, null, null, null
                )
            )
        }

        // Custom non-generic category is title-cased and truncated to max 28 chars
        assertEq(
            "custom title-cased", "Robotics & Hardware",
            CatalogueManager.detectCategory("robotics & hardware", "x", null, null, null, null, null, null, null, null, null)
        )
        assertEq(
            "custom uppercase acronym preserved", "Robotics & IOT",
            CatalogueManager.detectCategory("robotics & IOT", "x", null, null, null, null, null, null, null, null, null)
        )
        val longCat = CatalogueManager.detectCategory(
            "very long custom category label exceeding limit", "x",
            null, null, null, null, null, null, null, null, null
        )
        assertTrue("custom category max 28 chars", longCat.length <= 28 && longCat.isNotEmpty())

        // All 15 canonical categories via deterministic keyword scoring
        assertEq(
            "cat Security", "Security",
            CatalogueManager.detectCategory(
                null, "better-auth-best-practices", null, null, null,
                null, null, null, null, null, "OWASP hardening"
            )
        )
        assertEq(
            "cat Testing & QA", "Testing & QA",
            CatalogueManager.detectCategory(
                null, "sentry-find-bugs", null, null, null,
                null, null, null, null, null, "Playwright e2e tests"
            )
        )
        assertEq(
            "cat Data & Databases", "Data & Databases",
            CatalogueManager.detectCategory(
                null, "postgres", null, null, null,
                "npx", listOf("-y", "@modelcontextprotocol/server-postgres"), null, null, null, null
            )
        )
        assertEq(
            "cat Cloud & DevOps", "Cloud & DevOps",
            CatalogueManager.detectCategory(
                null, "vercel-deploy", null, null, null,
                null, null, "https://mcp.vercel.com", null, null, null
            )
        )
        assertEq(
            "cat UI & Design", "UI & Design",
            CatalogueManager.detectCategory(
                null, "generative_ui", null, null, null,
                null, null, null, null, null, "Interactive frontend components"
            )
        )
        assertEq(
            "cat Web & Search", "Web & Search",
            CatalogueManager.detectCategory(
                null, "brave-search", null, null, null,
                "npx", listOf("-y", "@modelcontextprotocol/server-brave-search"), null, null, null, null
            )
        )
        assertEq(
            "cat Documentation", "Documentation",
            CatalogueManager.detectCategory(
                null, "context7", null, null, null,
                null, null, "https://mcp.context7.com/mcp", null, null, "Up-to-date library docs"
            )
        )
        assertEq(
            "cat Quality & Review", "Quality & Review",
            CatalogueManager.detectCategory(
                null, "eslint", null, null, null,
                "npx", listOf("-y", "@eslint/mcp"), null, null, null, "Linting and hygiene"
            )
        )
        assertEq(
            "cat Optimization", "Optimization",
            CatalogueManager.detectCategory(
                null, "context-mode", null, null, null,
                null, null, null, null, null, "Reduce token usage and latency"
            )
        )
        assertEq(
            "cat Architecture", "Architecture",
            CatalogueManager.detectCategory(
                null, "architect-review", null, null, null,
                null, null, null, null, null, "Microservices API design and GraphQL patterns"
            )
        )
        assertEq(
            "cat Files & Local", "Files & Local",
            CatalogueManager.detectCategory(
                null, "filesystem", null, null, null,
                "npx", listOf("-y", "@modelcontextprotocol/server-filesystem", "/storage"), null, null, null, null
            )
        )
        assertEq(
            "cat Productivity", "Productivity",
            CatalogueManager.detectCategory(
                null, "notion", null, null, null,
                null, null, "https://mcp.notion.com/mcp", null, null, "Tasks and notes"
            )
        )
        assertEq(
            "cat AI & Agents", "AI & Agents",
            CatalogueManager.detectCategory(
                null, "sequential-thinking", null, null, null,
                "npx", listOf("-y", "@modelcontextprotocol/server-sequential-thinking"), null, null, null, null
            )
        )
        assertEq(
            "cat Developer Tools", "Developer Tools",
            CatalogueManager.detectCategory(
                null, "repomix", null, null, null,
                "npx", listOf("-y", "repomix", "--mcp"), null, null, null, "Pack repository code"
            )
        )
        assertEq(
            "cat System", "System",
            CatalogueManager.detectCategory(
                null, "agy-customizations", null, null, null,
                null, null, null, null, null, "Paragrav runtime settings"
            )
        )
        assertEq(
            "fallback General", "General",
            CatalogueManager.detectCategory(
                null, "xyzzy-quux", "Xyzzy", null, null,
                null, null, null, null, null, "Completely unrelated novelty item"
            )
        )

        // Weight test: tier-3 id/tags (weight 3) beats tier-1 description (weight 1)
        assertEq(
            "weight tier 3 beats tier 1", "Developer Tools",
            CatalogueManager.detectCategory(
                null, "git-helper", null, null, listOf("commit"),
                null, null, null, null, null, "security audit"
            )
        )

        // Priority tie-breaking test: equal score (3 vs 3) picks Security (#1) over System (#15)
        assertEq(
            "priority tie-break Security over System", "Security",
            CatalogueManager.detectCategory(
                null, "security-daemon", null, null, null,
                null, null, null, null, null, null
            )
        )
    }

    @Throws(Exception::class)
    private fun testListInstalledJsonCategoriesTagsAndSecretRedaction() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()

            // 1. Plugin with explicit alias category + tags + keywords
            val p1 = File(filesDir, ".gemini/config/plugins/my-ui-kit")
            assertTrue("mkdir p1", p1.mkdirs())
            Files.write(
                File(p1, "plugin.json").toPath(),
                (
                    "{\"name\":\"my-ui-kit\",\"displayName\":\"My UI Kit\",\"version\":\"1.2.0\"," +
                        "\"description\":\"Design system\",\"category\":\"UI & Visual\"," +
                        "\"tags\":[\"tailwind\"],\"keywords\":[\"components\",\"Tailwind\"]}"
                    ).toByteArray(StandardCharsets.UTF_8)
            )

            // 2. Plugin with .claude-plugin/plugin.json and generic category -> auto-detected
            val p2 = File(filesDir, ".gemini/config/plugins/sentry-skills/.claude-plugin")
            assertTrue("mkdir p2", p2.mkdirs())
            Files.write(
                File(p2, "plugin.json").toPath(),
                (
                    "{\"name\":\"sentry-skills\",\"description\":\"Find bugs and monitor crashes\"," +
                        "\"category\":\"custom\"}"
                    ).toByteArray(StandardCharsets.UTF_8)
            )

            // 3. User skill with multiline YAML >- and block tags
            val s1 = File(filesDir, ".gemini/config/skills/neon-postgres")
            assertTrue("mkdir s1", s1.mkdirs())
            Files.write(
                File(s1, "SKILL.md").toPath(),
                (
                    "---\nname: neon-postgres\ndescription: >-\n  Serverless Postgres best practices\n" +
                        "  for migrations and pooling.\ntags:\n  - postgres\n  - neon\n---\n# Neon\n"
                    ).toByteArray(StandardCharsets.UTF_8)
            )

            // 4. Builtin skill with literal | description
            val b1 = File(filesDir, ".gemini/antigravity-app/builtin/skills/agy-customizations")
            assertTrue("mkdir b1", b1.mkdirs())
            Files.write(
                File(b1, "SKILL.md").toPath(),
                (
                    "---\nname: agy-customizations\ndescription: |\n  Guide to Paragrav settings\n" +
                        "  and runtime customizations.\n---\n"
                    ).toByteArray(StandardCharsets.UTF_8)
            )

            // 5. mcp_config.json with secrets in env, headers, inline args, db URI, and query params
            val mcpFile = McpConfigManager.getMcpConfigFile(filesDir)
            assertTrue(
                "mcp parent exists",
                mcpFile.parentFile?.let { it.isDirectory || it.mkdirs() } == true
            )
            val secretEnv = "ghp_SUPER_SECRET_ENV_TOKEN_999"
            val secretHeader = "Bearer sk_SUPER_SECRET_HEADER_888"
            val secretFlagVal = "tok_INLINE_FLAG_SECRET_777"
            val secretSplitVal = "pwd_SPLIT_ARG_SECRET_666"
            val secretPgPass = "pg_DB_PASS_555"
            val secretQueryVal = "qkey_QUERY_SECRET_444"
            val secretUserPass = "alice:url_PASS_333"

            val rawMcpJson = "{\n" +
                "  \"mcpServers\": {\n" +
                "    \"postgres\": {\n" +
                "      \"command\": \"npx\",\n" +
                "      \"args\": [\n" +
                "        \"-y\",\n" +
                "        \"@modelcontextprotocol/server-postgres\",\n" +
                "        \"postgresql://admin:$secretPgPass@db.internal:5432/prod\",\n" +
                "        \"--api-key=$secretFlagVal\",\n" +
                "        \"--password\",\n" +
                "        \"$secretSplitVal\"\n" +
                "      ],\n" +
                "      \"env\": {\n" +
                "        \"GITHUB_PERSONAL_ACCESS_TOKEN\": \"$secretEnv\",\n" +
                "        \"EMPTY_VAR\": \"\"\n" +
                "      },\n" +
                "      \"disabled\": false,\n" +
                "      \"disabledTools\": [\"drop_table\"]\n" +
                "    },\n" +
                "    \"context7\": {\n" +
                "      \"serverUrl\": \"https://$secretUserPass@mcp.context7.com/mcp?mode=fast&api_key=$secretQueryVal\",\n" +
                "      \"headers\": {\n" +
                "        \"Authorization\": \"$secretHeader\",\n" +
                "        \"X-Custom\": \"nonempty\"\n" +
                "      }\n" +
                "    }\n" +
                "  }\n" +
                "}\n"
            Files.write(mcpFile.toPath(), rawMcpJson.toByteArray(StandardCharsets.UTF_8))

            val listedRaw = CatalogueManager.listInstalledJson(filesDir)

            // Strict secret safety: NONE of the raw secrets may appear anywhere in output JSON
            assertFalse("env secret redacted", listedRaw.contains(secretEnv))
            assertFalse("header secret redacted", listedRaw.contains(secretHeader))
            assertFalse("inline flag secret redacted", listedRaw.contains(secretFlagVal))
            assertFalse("split arg secret redacted", listedRaw.contains(secretSplitVal))
            assertFalse("postgres password redacted", listedRaw.contains(secretPgPass))
            assertFalse("query key secret redacted", listedRaw.contains(secretQueryVal))
            assertFalse("url userinfo secret redacted", listedRaw.contains(secretUserPass))

            val listed = JSONObject(listedRaw)
            assertTrue("listInstalledJson ok", listed.getBoolean("ok"))

            // Check plugins have category + tags
            val pDetails = listed.getJSONArray("pluginDetails")
            assertEq("pluginDetails length", 2, pDetails.length())
            val uiPlugin = pDetails.getJSONObject(0)
            assertEq("p1 id", "my-ui-kit", uiPlugin.getString("id"))
            assertEq("p1 category normalized", "UI & Design", uiPlugin.getString("category"))
            assertEq("p1 tags deduped", 2, uiPlugin.getJSONArray("tags").length())
            val sentryPlugin = pDetails.getJSONObject(1)
            assertEq("p2 auto-detected category", "Testing & QA", sentryPlugin.getString("category"))

            // Check skills have fixed multiline descriptions, category, and tags
            val sDetails = listed.getJSONArray("skillDetails")
            assertEq("skillDetails length", 2, sDetails.length())
            val neonSkill = sDetails.getJSONObject(0)
            assertEq(
                "s1 multiline desc",
                "Serverless Postgres best practices for migrations and pooling.",
                neonSkill.getString("description")
            )
            assertEq("s1 category", "Data & Databases", neonSkill.getString("category"))
            assertEq("s1 tags length", 2, neonSkill.getJSONArray("tags").length())
            val builtinSkill = sDetails.getJSONObject(1)
            assertTrue("b1 isBuiltin", builtinSkill.getBoolean("isBuiltin"))
            assertEq(
                "b1 literal desc",
                "Guide to Paragrav settings\nand runtime customizations.",
                builtinSkill.getString("description")
            )
            assertEq("b1 category", "System", builtinSkill.getString("category"))

            // Check sorted mcpServers and redacted mcpDetails
            val mcpIds = listed.getJSONArray("mcpServers")
            assertEq("mcpServers count", 2, mcpIds.length())
            assertEq("mcpServers[0] sorted", "context7", mcpIds.getString(0))
            assertEq("mcpServers[1] sorted", "postgres", mcpIds.getString(1))

            val mcpDetails = listed.getJSONArray("mcpDetails")
            val c7 = mcpDetails.getJSONObject(0)
            assertEq("c7 transport", "remote", c7.getString("transport"))
            assertEq(
                "c7 redacted serverUrl",
                "https://<redacted>@mcp.context7.com/mcp?mode=fast&api_key=<redacted>",
                c7.getString("serverUrl")
            )
            assertFalse("c7 has no raw headers object", c7.has("headers"))
            assertEq("c7 headerKeys count", 2, c7.getJSONArray("headerKeys").length())
            assertEq("c7 headerKeys[0]", "Authorization", c7.getJSONArray("headerKeys").getString(0))
            assertEq("c7 headerConfiguredCount", 2, c7.getInt("headerConfiguredCount"))
            assertEq("c7 category", "Documentation", c7.getString("category"))
            assertTrue("c7 has tags array", c7.has("tags"))

            val pg = mcpDetails.getJSONObject(1)
            assertEq("pg transport", "stdio", pg.getString("transport"))
            assertFalse("pg has no raw env object", pg.has("env"))
            assertEq("pg envKeys count", 2, pg.getJSONArray("envKeys").length())
            assertEq("pg envConfiguredCount (only non-empty)", 1, pg.getInt("envConfiguredCount"))
            assertEq("pg disabledTools[0]", "drop_table", pg.getJSONArray("disabledTools").getString(0))
            val pgArgs = pg.getJSONArray("args")
            assertEq("pg arg[0] untouched", "-y", pgArgs.getString(0))
            assertEq("pg arg[1] untouched", "@modelcontextprotocol/server-postgres", pgArgs.getString(1))
            assertEq("pg arg[2] db URI redacted", "postgresql://<redacted>", pgArgs.getString(2))
            assertEq("pg arg[3] inline flag redacted", "--api-key=<redacted>", pgArgs.getString(3))
            assertEq("pg arg[4] flag kept", "--password", pgArgs.getString(4))
            assertEq("pg arg[5] split secret redacted", "<redacted>", pgArgs.getString(5))
            assertEq("pg category", "Data & Databases", pg.getString("category"))
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testMcpInstallUpdateToggleUninstallAndPreservation() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val mcpFile = McpConfigManager.getMcpConfigFile(filesDir)
            assertTrue("mkdir config dir", mcpFile.parentFile?.mkdirs() == true)

            // Pre-populate mcp_config.json with top-level extra key + existing server with unknown fields
            val seed = "{\n" +
                "  \"customTopLevel\": {\"version\": 7},\n" +
                "  \"mcpServers\": {\n" +
                "    \"keep-me\": {\n" +
                "      \"serverUrl\": \"https://mcp.exa.ai/mcp\"\n" +
                "    },\n" +
                "    \"github\": {\n" +
                "      \"command\": \"npx\",\n" +
                "      \"args\": [\"-y\", \"@modelcontextprotocol/server-github\"],\n" +
                "      \"env\": {\"GITHUB_PERSONAL_ACCESS_TOKEN\": \"ghp_initial_secret\"},\n" +
                "      \"cwd\": \"/data/work\",\n" +
                "      \"disabled\": true,\n" +
                "      \"disabledTools\": [\"delete_repo\"],\n" +
                "      \"enabledTools\": [\"list_issues\"],\n" +
                "      \"toolConfig\": {\"timeout\": 30},\n" +
                "      \"oauth\": {\"clientId\": \"cid-1\"},\n" +
                "      \"extraUnknown\": \"must-survive\"\n" +
                "    }\n" +
                "  }\n" +
                "}\n"
            Files.write(mcpFile.toPath(), seed.toByteArray(StandardCharsets.UTF_8))

            // 1. Reconfigure github with __AGY_KEEP_EXISTING__ env -> preserves secret + all extra fields
            val updateGithub = JSONObject()
            updateGithub.put("kind", "mcp")
            updateGithub.put("mcpAction", "install")
            updateGithub.put("id", "github")
            updateGithub.put("transport", "stdio")
            updateGithub.put("command", "npx")
            updateGithub.put("args", JSONArray(listOf("-y", "@modelcontextprotocol/server-github")))
            val keepEnv = JSONObject()
            keepEnv.put("GITHUB_PERSONAL_ACCESS_TOKEN", McpConfigManager.KEEP_EXISTING_SENTINEL)
            keepEnv.put("NEW_EMPTY_IGNORED", "")
            updateGithub.put("env", keepEnv)

            val resp1Raw = McpConfigManager.handleMcpRequest(filesDir, updateGithub)
            assertFalse("install response leaks no secret", resp1Raw.contains("ghp_initial_secret"))
            val resp1 = JSONObject(resp1Raw)
            assertTrue("resp1 ok", resp1.getBoolean("ok"))
            assertTrue("resp1 sync", resp1.getBoolean("sync"))
            assertEq("resp1 kind", "mcp", resp1.getString("kind"))
            assertEq("resp1 action", "install", resp1.getString("action"))
            assertEq("resp1 id", "github", resp1.getString("id"))
            assertTrue(
                "resp1 preserves disabled=true when omitted",
                resp1.getJSONObject("mcp").getBoolean("disabled")
            )

            // Verify POSIX 0600 permissions (when supported by filesystem) and no leftover .tmp files
            try {
                val perms = Files.getPosixFilePermissions(mcpFile.toPath())
                assertEq("mcp_config.json mode is strictly 0600 (2 perms)", 2, perms.size)
                assertTrue("owner read", perms.contains(PosixFilePermission.OWNER_READ))
                assertTrue("owner write", perms.contains(PosixFilePermission.OWNER_WRITE))
            } catch (_: UnsupportedOperationException) {
                // Non-POSIX filesystem (e.g., Windows NTFS)
                assertTrue("owner read", mcpFile.canRead())
                assertTrue("owner write", mcpFile.canWrite())
            }
            for (fn in mcpFile.parentFile?.list().orEmpty()) {
                assertFalse("no leftover temp file: $fn", fn.endsWith(".tmp"))
            }

            // Inspect raw disk JSON to verify secret + extra fields + top-level + other server preserved
            val disk1 = JSONObject(String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8))
            assertEq(
                "top-level customTopLevel preserved", 7,
                disk1.getJSONObject("customTopLevel").getInt("version")
            )
            assertTrue(
                "other server keep-me preserved",
                disk1.getJSONObject("mcpServers").has("keep-me")
            )
            val ghDisk = disk1.getJSONObject("mcpServers").getJSONObject("github")
            assertEq(
                "existing env secret preserved", "ghp_initial_secret",
                ghDisk.getJSONObject("env").getString("GITHUB_PERSONAL_ACCESS_TOKEN")
            )
            assertFalse(
                "empty new env key not persisted",
                ghDisk.getJSONObject("env").has("NEW_EMPTY_IGNORED")
            )
            assertEq("cwd preserved", "/data/work", ghDisk.getString("cwd"))
            assertTrue("disabled preserved", ghDisk.getBoolean("disabled"))
            assertEq("disabledTools preserved", "delete_repo", ghDisk.getJSONArray("disabledTools").getString(0))
            assertEq("enabledTools preserved", "list_issues", ghDisk.getJSONArray("enabledTools").getString(0))
            assertEq("toolConfig preserved", 30, ghDisk.getJSONObject("toolConfig").getInt("timeout"))
            assertEq("oauth preserved", "cid-1", ghDisk.getJSONObject("oauth").getString("clientId"))
            assertEq("extraUnknown preserved", "must-survive", ghDisk.getString("extraUnknown"))

            // 2. Install postgres with secret-in-arg, then reconfigure with __AGY_KEEP_EXISTING__ in args[2]
            val installPg = JSONObject()
            installPg.put("kind", "mcp")
            installPg.put("id", "postgres")
            installPg.put("transport", "stdio")
            installPg.put("command", "npx")
            installPg.put(
                "args",
                JSONArray(
                    listOf(
                        "-y",
                        "@modelcontextprotocol/server-postgres",
                        "postgres://alice:pgSecret99@db.host:5432/app"
                    )
                )
            )
            val pgRespRaw = McpConfigManager.handleMcpRequest(filesDir, installPg)
            assertFalse("pg install response redacts db url", pgRespRaw.contains("pgSecret99"))
            assertTrue("pg install ok", JSONObject(pgRespRaw).getBoolean("ok"))

            val reconfigPg = JSONObject()
            reconfigPg.put("kind", "mcp")
            reconfigPg.put("mcpAction", "install")
            reconfigPg.put("id", "postgres")
            reconfigPg.put("transport", "stdio")
            reconfigPg.put("command", "npx")
            reconfigPg.put(
                "args",
                JSONArray(
                    listOf(
                        "-y",
                        "@modelcontextprotocol/server-postgres",
                        McpConfigManager.KEEP_EXISTING_SENTINEL
                    )
                )
            )
            val reconfigPgResp = JSONObject(McpConfigManager.handleMcpRequest(filesDir, reconfigPg))
            assertTrue("pg reconfigure with arg sentinel ok", reconfigPgResp.getBoolean("ok"))

            val disk2 = JSONObject(String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8))
            assertEq(
                "pg secret arg preserved on disk",
                "postgres://alice:pgSecret99@db.host:5432/app",
                disk2.getJSONObject("mcpServers").getJSONObject("postgres").getJSONArray("args").getString(2)
            )

            // Sentinel in arg when no existing arg exists MUST fail closed
            val badSentinelArg = JSONObject()
            badSentinelArg.put("kind", "mcp")
            badSentinelArg.put("id", "brand-new-pg")
            badSentinelArg.put("transport", "stdio")
            badSentinelArg.put("command", "npx")
            badSentinelArg.put("args", JSONArray(listOf("-y", McpConfigManager.KEEP_EXISTING_SENTINEL)))
            val badSentinelResp = JSONObject(McpConfigManager.handleMcpRequest(filesDir, badSentinelArg))
            assertFalse("sentinel arg without existing entry fails closed", badSentinelResp.getBoolean("ok"))

            // 3. Remote server headers preservation + clearHeaderKeys
            val installRemote = JSONObject()
            installRemote.put("kind", "mcp")
            installRemote.put("id", "private-mcp")
            installRemote.put("transport", "remote")
            installRemote.put("serverUrl", "https://mcp.private.example/mcp")
            val hdrs = JSONObject()
            hdrs.put("Authorization", "Bearer my-remote-secret")
            hdrs.put("X-Tenant", "acme")
            installRemote.put("headers", hdrs)
            assertTrue(
                "remote install ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, installRemote)).getBoolean("ok")
            )

            val updateRemote = JSONObject()
            updateRemote.put("kind", "mcp")
            updateRemote.put("id", "private-mcp")
            updateRemote.put("transport", "remote")
            updateRemote.put("serverUrl", "https://mcp.private.example/v2/mcp")
            val hdrsKeep = JSONObject()
            hdrsKeep.put("Authorization", "")
            updateRemote.put("headers", hdrsKeep)
            updateRemote.put("clearHeaderKeys", JSONArray(listOf("X-Tenant")))
            assertTrue(
                "remote update ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, updateRemote)).getBoolean("ok")
            )

            val disk3 = JSONObject(String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8))
            val remDisk = disk3.getJSONObject("mcpServers").getJSONObject("private-mcp")
            assertEq(
                "remote header preserved on blank", "Bearer my-remote-secret",
                remDisk.getJSONObject("headers").getString("Authorization")
            )
            assertFalse("cleared header removed", remDisk.getJSONObject("headers").has("X-Tenant"))

            // 4. clearEnvKeys removes existing env key
            val clearGithubEnv = JSONObject()
            clearGithubEnv.put("kind", "mcp")
            clearGithubEnv.put("id", "github")
            clearGithubEnv.put("transport", "stdio")
            clearGithubEnv.put("command", "npx")
            clearGithubEnv.put("clearEnvKeys", JSONArray(listOf("GITHUB_PERSONAL_ACCESS_TOKEN")))
            assertTrue(
                "clearEnvKeys ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, clearGithubEnv)).getBoolean("ok")
            )
            val disk4 = JSONObject(String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8))
            assertFalse(
                "github env removed when empty after clear",
                disk4.getJSONObject("mcpServers").getJSONObject("github").has("env")
            )

            // 5. Toggle preserves all fields & secrets
            val toggleOn = JSONObject()
            toggleOn.put("kind", "mcp")
            toggleOn.put("mcpAction", "toggle")
            toggleOn.put("id", "github")
            toggleOn.put("enabled", true)
            val toggleResp = JSONObject(McpConfigManager.handleMcpRequest(filesDir, toggleOn))
            assertTrue("toggle ok", toggleResp.getBoolean("ok"))
            assertEq("toggle action", "toggle", toggleResp.getString("action"))
            assertFalse(
                "github now enabled (disabled=false)",
                toggleResp.getJSONObject("mcp").getBoolean("disabled")
            )

            val disk5 = JSONObject(String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8))
            val ghToggled = disk5.getJSONObject("mcpServers").getJSONObject("github")
            assertFalse("disk disabled=false", ghToggled.getBoolean("disabled"))
            assertEq("extraUnknown survived toggle", "must-survive", ghToggled.getString("extraUnknown"))

            // Toggle non-existent id fails cleanly
            val toggleMissing = JSONObject()
            toggleMissing.put("kind", "mcp")
            toggleMissing.put("mcpAction", "toggle")
            toggleMissing.put("id", "does-not-exist")
            toggleMissing.put("enabled", true)
            assertFalse(
                "toggle missing fails",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, toggleMissing)).getBoolean("ok")
            )

            // 6. Uninstall removes target & is idempotent, preserving other servers
            val uninst = JSONObject()
            uninst.put("kind", "mcp")
            uninst.put("mcpAction", "uninstall")
            uninst.put("id", "postgres")
            val uninstResp = JSONObject(McpConfigManager.handleMcpRequest(filesDir, uninst))
            assertTrue("uninstall ok", uninstResp.getBoolean("ok"))
            assertEq("uninstall action", "uninstall", uninstResp.getString("action"))
            // Second uninstall is idempotent
            assertTrue(
                "second uninstall idempotent",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, uninst)).getBoolean("ok")
            )

            val disk6 = JSONObject(String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8))
            assertFalse("postgres removed", disk6.getJSONObject("mcpServers").has("postgres"))
            assertTrue("github still present", disk6.getJSONObject("mcpServers").has("github"))
            assertTrue("keep-me still present", disk6.getJSONObject("mcpServers").has("keep-me"))

            // 7. Corrupt mcp_config.json fails closed on write (does not overwrite user file)
            Files.write(mcpFile.toPath(), "{not-valid-json".toByteArray(StandardCharsets.UTF_8))
            val writeOnCorrupt = JSONObject(McpConfigManager.handleMcpRequest(filesDir, installPg))
            assertFalse("corrupt config fails closed", writeOnCorrupt.getBoolean("ok"))
            assertEq(
                "corrupt file untouched", "{not-valid-json",
                String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8)
            )
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testMcpValidationSecurity() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val usrBin = File(filesDir, "usr/bin")
            val runtimeBin = File(filesDir, "runtime/bin")
            val outsideDir = File(filesDir, "outside")
            assertTrue("mkdir usrBin", usrBin.mkdirs())
            assertTrue("mkdir runtimeBin", runtimeBin.mkdirs())
            assertTrue("mkdir outsideDir", outsideDir.mkdirs())

            val validUsrTool = File(usrBin, "custom-mcp")
            Files.write(validUsrTool.toPath(), "#!/bin/sh\n".toByteArray(StandardCharsets.UTF_8))
            val validRuntimeTool = File(runtimeBin, "rt-mcp")
            Files.write(validRuntimeTool.toPath(), "#!/bin/sh\n".toByteArray(StandardCharsets.UTF_8))
            val shellInUsrBin = File(usrBin, "bash")
            Files.write(shellInUsrBin.toPath(), "#!/bin/sh\n".toByteArray(StandardCharsets.UTF_8))
            val outsideTool = File(outsideDir, "evil-bin")
            Files.write(outsideTool.toPath(), "#!/bin/sh\n".toByteArray(StandardCharsets.UTF_8))
            val symlinkEscape = File(usrBin, "escape-mcp").toPath()
            val symlinksSupported = try {
                Files.createSymbolicLink(symlinkEscape, outsideTool.toPath())
                true
            } catch (_: UnsupportedOperationException) {
                false
            } catch (_: java.nio.file.FileSystemException) {
                false
            }

            // 1. ID validation
            val badIds = arrayOf<String?>(
                null, "", ".", "..", "a..b", "__proto__", "constructor", "prototype",
                "CONSTRUCTOR", "../evil", "a/b", "a\\b", "bad id", "bad\nid", "-flag",
                "_leading", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
            )
            for (bad in badIds) {
                assertFalse("reject bad mcp id <$bad>", McpConfigManager.isValidMcpId(bad))
            }
            val goodIds = arrayOf("context7", "github-mcp-server", "my_server.v1", "A1")
            for (good in goodIds) {
                assertTrue("accept valid mcp id <$good>", McpConfigManager.isValidMcpId(good))
            }

            // 2. Command validation
            val allowedCmds = arrayOf(
                "npx", "node", "python3", "python", "uvx",
                validUsrTool.absolutePath, validRuntimeTool.absolutePath
            )
            for (okCmd in allowedCmds) {
                assertEq(
                    "accept allowed command", okCmd,
                    McpConfigManager.validateMcpCommand(filesDir, okCmd)
                )
            }
            val badCmds = ArrayList<String>().apply {
                addAll(
                    listOf(
                        "", "sh", "bash", "zsh", "curl", "rm", "/bin/sh", "/system/bin/sh",
                        "npx; id", "npx && rm -rf /", "npx --version", "npx\nwhoami",
                        shellInUsrBin.absolutePath,
                        outsideTool.absolutePath,
                        "${usrBin.absolutePath}/../outside/evil-bin"
                    )
                )
                if (symlinksSupported) {
                    add(symlinkEscape.toFile().absolutePath)
                }
            }
            for (badCmd in badCmds) {
                var threw = false
                try {
                    McpConfigManager.validateMcpCommand(filesDir, badCmd)
                } catch (_: IllegalArgumentException) {
                    threw = true
                }
                assertTrue("reject unsafe command <$badCmd>", threw)
            }

            // 3. Remote serverUrl validation
            val allowedUrls = arrayOf(
                "https://mcp.context7.com/mcp",
                "https://mcp.stripe.com",
                "http://127.0.0.1:8080/mcp",
                "http://localhost:3000/mcp",
                "http://[::1]:8080/mcp"
            )
            for (okUrl in allowedUrls) {
                assertEq(
                    "accept allowed serverUrl", okUrl,
                    McpConfigManager.validateMcpServerUrl(okUrl)
                )
            }
            val badUrls = arrayOf(
                "", "   ", "http://mcp.example.com/mcp", "http://127.0.0.1.evil.com/mcp",
                "ftp://mcp.example.com/mcp", "file:///etc/passwd", "javascript:alert(1)",
                "https://user:pass@mcp.example.com/mcp",
                "https://mcp.example.com/mcp\r\nX-Injected: 1",
                "https://mcp.example.com/mcp with space"
            )
            for (badUrl in badUrls) {
                var threw = false
                try {
                    McpConfigManager.validateMcpServerUrl(badUrl)
                } catch (_: IllegalArgumentException) {
                    threw = true
                }
                assertTrue("reject unsafe serverUrl <$badUrl>", threw)
            }

            // 4. Control chars in args, headers, env keys & prototype keys rejected via handleMcpRequest
            val badArgReq = JSONObject()
            badArgReq.put("kind", "mcp")
            badArgReq.put("id", "bad-args")
            badArgReq.put("transport", "stdio")
            badArgReq.put("command", "npx")
            badArgReq.put("args", JSONArray(listOf("line1\nline2")))
            assertFalse(
                "reject newline in arg",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, badArgReq)).getBoolean("ok")
            )

            val badEnvKeyReq = JSONObject()
            badEnvKeyReq.put("kind", "mcp")
            badEnvKeyReq.put("id", "bad-env")
            badEnvKeyReq.put("transport", "stdio")
            badEnvKeyReq.put("command", "npx")
            val badEnv = JSONObject()
            badEnv.put("__proto__", "pollute")
            badEnvKeyReq.put("env", badEnv)
            assertFalse(
                "reject __proto__ env key",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, badEnvKeyReq)).getBoolean("ok")
            )

            val badHdrValReq = JSONObject()
            badHdrValReq.put("kind", "mcp")
            badHdrValReq.put("id", "bad-hdr")
            badHdrValReq.put("transport", "remote")
            badHdrValReq.put("serverUrl", "https://mcp.example.com/mcp")
            val badHdr = JSONObject()
            badHdr.put("Authorization", "Bearer abc\r\nX-Evil: 1")
            badHdrValReq.put("headers", badHdr)
            assertFalse(
                "reject CRLF in header value",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, badHdrValReq)).getBoolean("ok")
            )

            // Too many args (>32) rejected
            val tooManyArgs = JSONObject()
            tooManyArgs.put("kind", "mcp")
            tooManyArgs.put("id", "many-args")
            tooManyArgs.put("transport", "stdio")
            tooManyArgs.put("command", "npx")
            val bigArr = JSONArray()
            for (i in 0 until 33) {
                bigArr.put("a$i")
            }
            tooManyArgs.put("args", bigArr)
            assertFalse(
                "reject >32 args",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, tooManyArgs)).getBoolean("ok")
            )

            // Verify installAsync routes kind=mcp synchronously without invoking EventEmitter
            val emitterCalled = booleanArrayOf(false)
            val guardEmitter = CatalogueManager.EventEmitter { _, _, _, _, _, _, _ ->
                emitterCalled[0] = true
            }
            val syncNullCtxResp = CatalogueManager.installAsync(
                null,
                "{\"kind\":\"mcp\",\"id\":\"context7\",\"serverUrl\":\"https://mcp.context7.com/mcp\"}",
                guardEmitter
            )
            val syncNullObj = JSONObject(syncNullCtxResp)
            assertFalse("sync mcp null ctx fails cleanly", syncNullObj.getBoolean("ok"))
            assertTrue("sync mcp returns sync=true", syncNullObj.getBoolean("sync"))
            assertEq("sync mcp returns kind=mcp", "mcp", syncNullObj.getString("kind"))
            assertFalse("sync mcp never invokes EventEmitter", emitterCalled[0])

            // Verify additional inline arg redaction patterns (--url=postgres://, --token -dashSecret,
            // uppercase schemes, query email '@', and password containing '@')
            val extraArgs = JSONArray(
                listOf(
                    "-y",
                    "shadcn@latest",
                    "--url=postgres://u:p@host:5432/db",
                    "--endpoint=https://api.example.com/mcp?v=2&token=secretTok",
                    "--token",
                    "-dashPrefixedSecretToken",
                    "HTTPS://api.example.com/mcp?api_key=UPPER_SECRET&mode=fast",
                    "--endpoint=HTTPS://api.example.com/mcp?token=UPPER_FLAG_SECRET",
                    "https://mcp.example.com?email=alice@example.com",
                    "https://user:p@ss@host.example.com/mcp?api_key=k1"
                )
            )
            val redactedExtra = McpConfigManager.redactArgs(extraArgs)
            assertEq("benign npm tag untouched", "shadcn@latest", redactedExtra.getString(1))
            assertEq("--url=postgres redacted", "--url=postgres://<redacted>", redactedExtra.getString(2))
            assertEq(
                "--endpoint query token redacted",
                "--endpoint=https://api.example.com/mcp?v=2&token=<redacted>", redactedExtra.getString(3)
            )
            assertEq("--token flag kept", "--token", redactedExtra.getString(4))
            assertEq("dash-prefixed split token redacted", "<redacted>", redactedExtra.getString(5))
            assertEq(
                "uppercase HTTPS scheme query secret redacted",
                "HTTPS://api.example.com/mcp?api_key=<redacted>&mode=fast", redactedExtra.getString(6)
            )
            assertEq(
                "uppercase --endpoint=HTTPS scheme token redacted",
                "--endpoint=HTTPS://api.example.com/mcp?token=<redacted>", redactedExtra.getString(7)
            )
            assertEq(
                "query email @ not over-matched as userinfo",
                "https://mcp.example.com?email=alice@example.com", redactedExtra.getString(8)
            )
            assertEq(
                "password containing @ fully redacted",
                "https://<redacted>@host.example.com/mcp?api_key=<redacted>", redactedExtra.getString(9)
            )
            assertFalse("no partial @-password leak", redactedExtra.getString(9).contains("ss"))

            // Verify stale legacy "url" key is removed on remote update and remote->stdio conversion
            val legacyMcpFile = McpConfigManager.getMcpConfigFile(filesDir)
            assertTrue(
                "legacy parent exists",
                legacyMcpFile.parentFile?.let { it.isDirectory || it.mkdirs() } == true
            )
            Files.write(
                legacyMcpFile.toPath(),
                (
                    "{\"mcpServers\":{\"legacy-remote\":{\"url\":\"https://old.example.com/mcp\"," +
                        "\"disabledTools\":[\"t1\"]}}}"
                    ).toByteArray(StandardCharsets.UTF_8)
            )
            val updateLegacyRemote = JSONObject()
            updateLegacyRemote.put("kind", "mcp")
            updateLegacyRemote.put("id", "legacy-remote")
            updateLegacyRemote.put("transport", "remote")
            updateLegacyRemote.put("serverUrl", "https://new.example.com/mcp")
            assertTrue(
                "update legacy remote ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, updateLegacyRemote)).getBoolean("ok")
            )
            val diskAfterRemote = JSONObject(
                String(Files.readAllBytes(legacyMcpFile.toPath()), StandardCharsets.UTF_8)
            )
            val updatedLegacyRemote = diskAfterRemote.getJSONObject("mcpServers").getJSONObject("legacy-remote")
            assertFalse("stale legacy url removed on remote update", updatedLegacyRemote.has("url"))
            assertEq("new serverUrl set", "https://new.example.com/mcp", updatedLegacyRemote.getString("serverUrl"))
            assertEq(
                "disabledTools preserved on legacy update", "t1",
                updatedLegacyRemote.getJSONArray("disabledTools").getString(0)
            )

            // Re-seed legacy url and convert remote -> stdio
            Files.write(
                legacyMcpFile.toPath(),
                (
                    "{\"mcpServers\":{\"legacy-to-stdio\":{\"url\":\"https://old.example.com/mcp\"," +
                        "\"disabledTools\":[\"t2\"]}}}"
                    ).toByteArray(StandardCharsets.UTF_8)
            )
            val convertToStdio = JSONObject()
            convertToStdio.put("kind", "mcp")
            convertToStdio.put("id", "legacy-to-stdio")
            convertToStdio.put("transport", "stdio")
            convertToStdio.put("command", "npx")
            convertToStdio.put("args", JSONArray(listOf("-y", "repomix", "--mcp")))
            val convResp = JSONObject(McpConfigManager.handleMcpRequest(filesDir, convertToStdio))
            assertTrue("convert legacy remote->stdio ok", convResp.getBoolean("ok"))
            assertEq(
                "converted detail reports stdio transport", "stdio",
                convResp.getJSONObject("mcp").getString("transport")
            )
            assertEq(
                "converted detail serverUrl empty", "",
                convResp.getJSONObject("mcp").getString("serverUrl")
            )
            val diskAfterStdio = JSONObject(
                String(Files.readAllBytes(legacyMcpFile.toPath()), StandardCharsets.UTF_8)
            )
            val convertedDisk = diskAfterStdio.getJSONObject("mcpServers").getJSONObject("legacy-to-stdio")
            assertFalse("stale legacy url removed on remote->stdio conversion", convertedDisk.has("url"))
            assertFalse("serverUrl absent on stdio", convertedDisk.has("serverUrl"))
            assertEq(
                "disabledTools preserved on conversion", "t2",
                convertedDisk.getJSONArray("disabledTools").getString(0)
            )
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testMcpAuditHardeningRegressions() {
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val mcpFile = McpConfigManager.getMcpConfigFile(filesDir)
            assertTrue(
                "mkdir mcp config parent",
                mcpFile.parentFile?.let { it.isDirectory || it.mkdirs() } == true
            )

            // 1. Corrupt JSON in appendInstalledMcpFields & handleMcpRequest must NEVER log raw secrets
            val rawSecret = "sk_CORRUPT_LOGCAT_SECRET_DO_NOT_LEAK_98765"
            val corruptPayload = "{\"mcpServers\":{\"bad\":{\"env\":{\"API_KEY\":\"$rawSecret\"}"
            Files.write(mcpFile.toPath(), corruptPayload.toByteArray(StandardCharsets.UTF_8))
            val loggedWarnings = ArrayList<String>()
            McpConfigManager.testWarnLogger = McpConfigManager.WarnLogger { message ->
                loggedWarnings.add(message)
            }
            try {
                val listed = CatalogueManager.listInstalledJson(filesDir)
                assertFalse("listInstalledJson leaks no corrupt secret", listed.contains(rawSecret))
                assertTrue("corrupt JSON logged warning", loggedWarnings.isNotEmpty())
                for (w in loggedWarnings) {
                    assertFalse("appendInstalledMcpFields log leaks no secret: $w", w.contains(rawSecret))
                    assertFalse("appendInstalledMcpFields log leaks no raw json: $w", w.contains("API_KEY"))
                }

                loggedWarnings.clear()
                val installOnCorrupt = JSONObject()
                installOnCorrupt.put("kind", "mcp")
                installOnCorrupt.put("id", "other")
                installOnCorrupt.put("transport", "stdio")
                installOnCorrupt.put("command", "npx")
                val corruptResp = McpConfigManager.handleMcpRequest(filesDir, installOnCorrupt)
                assertFalse("corrupt write fails closed", JSONObject(corruptResp).getBoolean("ok"))
                assertFalse("corrupt write response leaks no secret", corruptResp.contains(rawSecret))
                for (w in loggedWarnings) {
                    assertFalse("handleMcpRequest log leaks no secret: $w", w.contains(rawSecret))
                }

                // Direct Android JSONTokener.syntaxError message sanitization check
                val androidStyleErr = JSONException(
                    "Unterminated object at character 42 of $corruptPayload"
                )
                val sanitized = McpConfigManager.sanitizeJsonParseError(androidStyleErr)
                assertTrue("sanitized error keeps char pos", sanitized.contains("at character 42"))
                assertFalse("sanitized error drops raw secret", sanitized.contains(rawSecret))
            } finally {
                McpConfigManager.testWarnLogger = null
            }

            // 2. Extended inline arg redaction (-H/--header, --key/--pwd/--pat, embedded URLs, -h safe)
            val auditArgs = JSONArray(
                listOf(
                    "-H", "X-Api-Key: secretHdr1",
                    "--header", "X-Auth-Token: secretHdr2",
                    "--header", "Cookie: sid=secretCookie3",
                    "-H=Authorization: Bearer secretHdr4",
                    "--header=X-Api-Key: secretHdr5",
                    "-h", "localhost",
                    "--key=secretKey6",
                    "--key", "secretKey7",
                    "--pwd=secretPwd8",
                    "--pwd", "secretPwd9",
                    "--pat=ghp_secretPat10",
                    "--pat", "ghp_secretPat11",
                    "X-Api-Key: standaloneSecret12",
                    "X-Auth-Token: standaloneSecret13",
                    "Cookie: sid=standaloneSecret14",
                    "URL=https://api.example.com/mcp?api_key=embedSecret15&mode=fast",
                    "--config={\"url\":\"https://api.example.com/mcp?token=jsonSecret16&v=1\"}",
                    "WS=wss://rt.example.com/stream?token=wsSecret17"
                )
            )
            val red = McpConfigManager.redactArgs(auditArgs)
            val redAll = red.toString()
            val forbidden = arrayOf(
                "secretHdr1", "secretHdr2", "secretCookie3", "secretHdr4", "secretHdr5",
                "secretKey6", "secretKey7", "secretPwd8", "secretPwd9",
                "ghp_secretPat10", "ghp_secretPat11",
                "standaloneSecret12", "standaloneSecret13", "standaloneSecret14",
                "embedSecret15", "jsonSecret16", "wsSecret17"
            )
            for (s in forbidden) {
                assertFalse("extended arg redaction hides $s", redAll.contains(s))
            }
            assertEq("-H value redacted", "<redacted>", red.getString(1))
            assertEq("--header X-Auth-Token redacted", "<redacted>", red.getString(3))
            assertEq("--header Cookie redacted", "<redacted>", red.getString(5))
            assertEq("-H= redacted", "-H=<redacted>", red.getString(6))
            assertEq("--header= redacted", "--header=<redacted>", red.getString(7))
            assertEq("lowercase -h host preserved", "localhost", red.getString(9))
            assertEq("--key= redacted", "--key=<redacted>", red.getString(10))
            assertEq("--key split redacted", "<redacted>", red.getString(12))
            assertEq("--pwd= redacted", "--pwd=<redacted>", red.getString(13))
            assertEq("--pwd split redacted", "<redacted>", red.getString(15))
            assertEq("--pat= redacted", "--pat=<redacted>", red.getString(16))
            assertEq("--pat split redacted", "<redacted>", red.getString(18))
            assertEq("standalone X-Api-Key redacted", "X-Api-Key: <redacted>", red.getString(19))
            assertEq("standalone X-Auth-Token redacted", "X-Auth-Token: <redacted>", red.getString(20))
            assertEq("standalone Cookie redacted", "Cookie: <redacted>", red.getString(21))
            assertEq(
                "URL= embedded query secret redacted",
                "URL=https://api.example.com/mcp?api_key=<redacted>&mode=fast", red.getString(22)
            )
            assertEq(
                "JSON flag embedded URL token redacted",
                "--config={\"url\":\"https://api.example.com/mcp?token=<redacted>&v=1\"}", red.getString(23)
            )
            assertEq(
                "wss:// embedded URL token redacted",
                "WS=wss://rt.example.com/stream?token=<redacted>", red.getString(24)
            )

            // 3. Dangerous loader/interpreter/path env keys rejected
            Files.write(mcpFile.toPath(), "{\"mcpServers\":{}}".toByteArray(StandardCharsets.UTF_8))
            val dangerousKeys = arrayOf(
                "PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "LD_AUDIT",
                "DYLD_INSERT_LIBRARIES", "NODE_OPTIONS",
                "PYTHONPATH", "PYTHONSTARTUP", "PYTHONHOME", "PYTHONUSERBASE",
                "BASH_ENV", "ENV", "IFS", "PERL5OPT", "RUBYOPT", "UV_PYTHON"
            )
            for (dk in dangerousKeys) {
                assertTrue("isDangerousEnvKey($dk)", McpConfigManager.isDangerousEnvKey(dk))
                val req = JSONObject()
                req.put("kind", "mcp")
                req.put("id", "env-test")
                req.put("transport", "stdio")
                req.put("command", "npx")
                val env = JSONObject()
                env.put(dk, "/tmp/evil")
                req.put("env", env)
                val resp = JSONObject(McpConfigManager.handleMcpRequest(filesDir, req))
                assertFalse("reject dangerous env key $dk", resp.getBoolean("ok"))
            }
            assertFalse("safe env key allowed", McpConfigManager.isDangerousEnvKey("GITHUB_PERSONAL_ACCESS_TOKEN"))

            // 4. cwd validation, clearing with "", and stdio -> remote cwd removal
            assertEq("normalize valid cwd", "/data/work/proj", McpConfigManager.validateCwd("/data//work/proj/"))
            assertEq("root cwd valid", "/", McpConfigManager.validateCwd("/"))
            assertEq("empty cwd allowed to clear", "", McpConfigManager.validateCwd(""))
            val badCwds = arrayOf("relative/dir", "../escape", "/data/../etc", "/data/./work", "/data\\work")
            for (badCwd in badCwds) {
                var threw = false
                try {
                    McpConfigManager.validateCwd(badCwd)
                } catch (_: IllegalArgumentException) {
                    threw = true
                }
                assertTrue("reject bad cwd <$badCwd>", threw)
            }

            val stdioWithCwd = JSONObject()
            stdioWithCwd.put("kind", "mcp")
            stdioWithCwd.put("id", "cwd-srv")
            stdioWithCwd.put("transport", "stdio")
            stdioWithCwd.put("command", "npx")
            stdioWithCwd.put("cwd", "/data/work")
            assertTrue(
                "install stdio with cwd ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, stdioWithCwd)).getBoolean("ok")
            )

            // Clearing cwd with "" removes cwd on disk
            val clearCwd = JSONObject()
            clearCwd.put("kind", "mcp")
            clearCwd.put("id", "cwd-srv")
            clearCwd.put("transport", "stdio")
            clearCwd.put("command", "npx")
            clearCwd.put("cwd", "")
            assertTrue(
                "clear cwd with empty string ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, clearCwd)).getBoolean("ok")
            )
            val diskCleared = JSONObject(
                String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8)
            )
            assertFalse(
                "cwd removed when set to empty string",
                diskCleared.getJSONObject("mcpServers").getJSONObject("cwd-srv").has("cwd")
            )

            // Re-add cwd, then convert stdio -> remote -> cwd must be removed
            assertTrue(
                "re-set cwd ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, stdioWithCwd)).getBoolean("ok")
            )
            val convertRemote = JSONObject()
            convertRemote.put("kind", "mcp")
            convertRemote.put("id", "cwd-srv")
            convertRemote.put("transport", "remote")
            convertRemote.put("serverUrl", "https://mcp.example.com/mcp")
            assertTrue(
                "convert stdio->remote ok",
                JSONObject(McpConfigManager.handleMcpRequest(filesDir, convertRemote)).getBoolean("ok")
            )
            val diskConverted = JSONObject(
                String(Files.readAllBytes(mcpFile.toPath()), StandardCharsets.UTF_8)
            )
            assertFalse(
                "stale cwd removed on stdio->remote conversion",
                diskConverted.getJSONObject("mcpServers").getJSONObject("cwd-srv").has("cwd")
            )
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testCatalogueHardeningRegressions() {
        // 1. sanitizeId rejects leading '.' and unsafe chars
        val badIds = arrayOf<String?>(
            null, "", "   ", ".", "..", ".hidden", ".git", "a..b", "a/b", "a\\b", "bad id", "../evil"
        )
        for (bad in badIds) {
            assertEq("sanitizeId rejects <$bad>", "", CatalogueManager.sanitizeId(bad))
        }
        assertEq("sanitizeId accepts valid id", "my-skill_v1.2", CatalogueManager.sanitizeId("  my-skill_v1.2  "))

        // 2. unquoteYamlScalar single-pass escape order (\\n stays literal \n, \n becomes newline)
        assertEq(
            "escaped backslash before n stays literal",
            "a\\nb", CatalogueManager.unquoteYamlScalar("\"a\\\\nb\"")
        )
        assertEq(
            "newline escape becomes newline",
            "line1\nline2", CatalogueManager.unquoteYamlScalar("\"line1\\nline2\"")
        )
        assertEq(
            "escaped quote unquoted",
            "say \"hi\"", CatalogueManager.unquoteYamlScalar("\"say \\\"hi\\\"\"")
        )
        assertEq(
            "single-quoted escaped apostrophe",
            "it's", CatalogueManager.unquoteYamlScalar("'it''s'")
        )

        // 3. ACTIVE_JOBS lock in uninstall() and unpackContainerSkills() + unrelated skill preservation
        val root = createTempRoot()
        try {
            val filesDir = root.toFile()
            val skillsDir = File(filesDir, ".gemini/config/skills")
            val existingSkill = File(skillsDir, "user-skill")
            assertTrue("mkdir user-skill", existingSkill.mkdirs())
            Files.write(
                File(existingSkill, "SKILL.md").toPath(),
                "---\nname: user-skill\ndescription: original\n---\n".toByteArray(StandardCharsets.UTF_8)
            )

            // Busy skill locked in ACTIVE_JOBS cannot be uninstalled
            val lockKey = CatalogueManager.buildJobLockKey(false, "user-skill")
            CatalogueManager.ACTIVE_JOBS[lockKey] = true
            try {
                val busyResp = JSONObject(CatalogueManager.uninstall(filesDir, "user-skill", false))
                assertFalse("uninstall rejects busy target", busyResp.getBoolean("ok"))
                assertTrue("busy skill directory preserved", existingSkill.isDirectory)
            } finally {
                CatalogueManager.ACTIVE_JOBS.remove(lockKey)
            }

            // Prepare vault repo containing 3 child skills: user-skill (unrelated), busy-child, fresh-child
            val repoRoot = root.resolve("vault-repo").toFile()
            val childUnrelated = File(repoRoot, "skills/user-skill")
            val childBusy = File(repoRoot, "skills/busy-child")
            val childFresh = File(repoRoot, "skills/fresh-child")
            assertTrue("mkdir childUnrelated", childUnrelated.mkdirs())
            assertTrue("mkdir childBusy", childBusy.mkdirs())
            assertTrue("mkdir childFresh", childFresh.mkdirs())
            Files.write(File(childUnrelated, "SKILL.md").toPath(), "OVERWRITTEN".toByteArray(StandardCharsets.UTF_8))
            Files.write(File(childBusy, "SKILL.md").toPath(), "BUSY".toByteArray(StandardCharsets.UTF_8))
            Files.write(File(childFresh, "SKILL.md").toPath(), "FRESH_V1".toByteArray(StandardCharsets.UTF_8))

            val busyChildKey = CatalogueManager.buildJobLockKey(false, "busy-child")
            CatalogueManager.ACTIVE_JOBS[busyChildKey] = true
            try {
                CatalogueManager.unpackContainerSkills(repoRoot, skillsDir, true, "my-vault", true)
            } finally {
                CatalogueManager.ACTIVE_JOBS.remove(busyChildKey)
            }

            // Unrelated skill MUST NOT be overwritten
            val userSkillContent = String(
                Files.readAllBytes(File(existingSkill, "SKILL.md").toPath()),
                StandardCharsets.UTF_8
            )
            assertTrue("unrelated skill not clobbered", userSkillContent.contains("original"))
            // Busy child skill MUST be skipped
            assertFalse("busy child skill skipped during unpack", File(skillsDir, "busy-child").exists())
            // Fresh child skill unpacked and marked owned by my-vault
            assertEq(
                "fresh child unpacked", "FRESH_V1",
                String(
                    Files.readAllBytes(File(skillsDir, "fresh-child/SKILL.md").toPath()),
                    StandardCharsets.UTF_8
                )
            )
            assertEq(
                "fresh child owner marker recorded", "my-vault",
                String(
                    Files.readAllBytes(
                        File(skillsDir, "fresh-child/${CatalogueManager.VAULT_OWNER_MARKER}").toPath()
                    ),
                    StandardCharsets.UTF_8
                ).trim()
            )
            // Re-unpacking same vault updates its own child skill
            Files.write(File(childFresh, "SKILL.md").toPath(), "FRESH_V2".toByteArray(StandardCharsets.UTF_8))
            CatalogueManager.unpackContainerSkills(repoRoot, skillsDir, true, "my-vault", true)
            assertEq(
                "same vault updates own child skill", "FRESH_V2",
                String(
                    Files.readAllBytes(File(skillsDir, "fresh-child/SKILL.md").toPath()),
                    StandardCharsets.UTF_8
                )
            )
            // Active lock released after unpack
            assertFalse(
                "fresh-child lock released",
                CatalogueManager.ACTIVE_JOBS.containsKey(CatalogueManager.buildJobLockKey(false, "fresh-child"))
            )

            // Free uninstall succeeds and releases lock
            val freeResp = JSONObject(CatalogueManager.uninstall(filesDir, "user-skill", false))
            assertTrue("uninstall succeeds when unlocked", freeResp.getBoolean("ok"))
            assertFalse("uninstalled skill removed", existingSkill.exists())
            assertFalse("uninstall releases lock", CatalogueManager.ACTIVE_JOBS.containsKey(lockKey))

            // Plugin hasRules true/false check (single rulesDir.list() path)
            val pluginWithRules = File(filesDir, ".gemini/config/plugins/p-rules/rules")
            assertTrue("mkdir p-rules", pluginWithRules.mkdirs())
            Files.write(File(pluginWithRules, "AGENTS.md").toPath(), "# rules\n".toByteArray(StandardCharsets.UTF_8))
            val pluginEmptyRules = File(filesDir, ".gemini/config/plugins/p-empty/rules")
            assertTrue("mkdir p-empty", pluginEmptyRules.mkdirs())
            val listed = JSONObject(CatalogueManager.listInstalledJson(filesDir))
            val pDetails = listed.getJSONArray("pluginDetails")
            assertEq("p-empty hasRules false", false, pDetails.getJSONObject(0).getBoolean("hasRules"))
            assertEq("p-rules hasRules true", true, pDetails.getJSONObject(1).getBoolean("hasRules"))
        } finally {
            deleteTree(root)
        }
    }

    @Throws(Exception::class)
    private fun testV242PluginHooksAndPartnerCategories() {
        val root = createTempRoot()
        try {
            val filesDir = root.resolve("files").toFile()

            // 1. Plugin with hooks/ directory
            val hooksDir = File(filesDir, ".gemini/config/plugins/p-hooks-dir/hooks")
            assertTrue("mkdir hooks/", hooksDir.mkdirs())
            Files.write(File(hooksDir, "pre-tool.sh").toPath(), "#!/bin/sh\n".toByteArray(StandardCharsets.UTF_8))

            // 2. Plugin with top-level hooks.json
            val hooksJsonPlugin = File(filesDir, ".gemini/config/plugins/p-hooks-json")
            assertTrue("mkdir p-hooks-json", hooksJsonPlugin.mkdirs())
            Files.write(File(hooksJsonPlugin, "hooks.json").toPath(), "{\"PreToolUse\":[]}".toByteArray(StandardCharsets.UTF_8))

            // 3. Plugin with manifest hooks array
            val manifestHooksPlugin = File(filesDir, ".gemini/config/plugins/p-hooks-manifest")
            assertTrue("mkdir p-hooks-manifest", manifestHooksPlugin.mkdirs())
            Files.write(
                File(manifestHooksPlugin, "plugin.json").toPath(),
                "{\"name\":\"p-hooks-manifest\",\"hooks\":[{\"event\":\"PreToolUse\"}]}".toByteArray(StandardCharsets.UTF_8),
            )

            // 4. Plain plugin with no hooks
            val plainPlugin = File(filesDir, ".gemini/config/plugins/p-no-hooks")
            assertTrue("mkdir p-no-hooks", plainPlugin.mkdirs())
            Files.write(
                File(plainPlugin, "plugin.json").toPath(),
                "{\"name\":\"p-no-hooks\",\"hooks\":[]}".toByteArray(StandardCharsets.UTF_8),
            )

            val listed = JSONObject(CatalogueManager.listInstalledJson(filesDir))
            val details = listed.getJSONArray("pluginDetails")
            val byId = HashMap<String, JSONObject>()
            for (i in 0 until details.length()) {
                val obj = details.getJSONObject(i)
                byId[obj.getString("id")] = obj
            }
            assertEq("p-hooks-dir hasHooks true", true, byId["p-hooks-dir"]!!.getBoolean("hasHooks"))
            assertEq("p-hooks-json hasHooks true", true, byId["p-hooks-json"]!!.getBoolean("hasHooks"))
            assertEq("p-hooks-manifest hasHooks true", true, byId["p-hooks-manifest"]!!.getBoolean("hasHooks"))
            assertEq("p-no-hooks hasHooks false", false, byId["p-no-hooks"]!!.getBoolean("hasHooks"))

            // 5. v2.42.0 new official & partner plugin categories
            assertEq(
                "gemini-api -> AI & Agents",
                "AI & Agents",
                CatalogueManager.detectCategory("", "gemini-api", "Gemini API", "Gemini API", emptyList(), null, null, null, null, null, ""),
            )
            assertEq(
                "datadog -> Cloud & DevOps",
                "Cloud & DevOps",
                CatalogueManager.detectCategory("", "datadog", "Datadog", "Datadog", emptyList(), null, null, null, null, null, ""),
            )
            assertEq(
                "crowdstrike -> Security",
                "Security",
                CatalogueManager.detectCategory("", "crowdstrike", "CrowdStrike", "CrowdStrike", emptyList(), null, null, null, null, null, ""),
            )
            assertEq(
                "canva -> UI & Design",
                "UI & Design",
                CatalogueManager.detectCategory("", "canva", "Canva", "Canva", emptyList(), null, null, null, null, null, ""),
            )
            assertEq(
                "docusign -> Productivity",
                "Productivity",
                CatalogueManager.detectCategory("", "docusign", "DocuSign", "DocuSign", emptyList(), null, null, null, null, null, ""),
            )
            assertEq(
                "databricks -> Data & Databases",
                "Data & Databases",
                CatalogueManager.detectCategory("", "databricks", "Databricks", "Databricks", emptyList(), null, null, null, null, null, ""),
            )
            assertEq(
                "sonarqube -> Quality & Review",
                "Quality & Review",
                CatalogueManager.detectCategory("", "sonarqube", "SonarQube", "SonarQube", emptyList(), null, null, null, null, null, ""),
            )
            assertEq(
                "dropbox -> Files & Local",
                "Files & Local",
                CatalogueManager.detectCategory("", "dropbox", "Dropbox", "Dropbox", emptyList(), null, null, null, null, null, ""),
            )
        } finally {
            deleteTree(root)
        }
    }

    @Test
    @Throws(Exception::class)
    fun runSuite() {
        passed = 0
        testPinnedRtkReleaseAndSha256()
        testDownloadUrlValidation()
        testUnzipBoundsAndTraversalProtection()
        testDeleteRecursiveIsSymlinkSafe()
        testRunBoundedWithDrainPrevents64kDeadlock()
        testYamlMultilineFrontmatterAndTags()
        testDetectCategoryAllCanonicalAndEdgeCases()
        testListInstalledJsonCategoriesTagsAndSecretRedaction()
        testMcpInstallUpdateToggleUninstallAndPreservation()
        testMcpValidationSecurity()
        testMcpAuditHardeningRegressions()
        testCatalogueHardeningRegressions()
        testV242PluginHooksAndPartnerCategories()
        println("CatalogueManagerTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        @Throws(Exception::class)
        fun main(args: Array<String>) {
            CatalogueManagerTest().runSuite()
        }
    }
}
