import java.io.File
import org.jetbrains.kotlin.gradle.dsl.JvmDefaultMode
import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

// Paragrav Android Host (:app) — single source of truth: ../config/app.env (fail-closed if missing or malformed)
fun loadAppEnv(): Map<String, String> {
    val envFile = rootProject.file("config/app.env")
    require(envFile.isFile) { "Missing required config/app.env at ${envFile.absolutePath}" }
    val map = LinkedHashMap<String, String>()
    envFile.readLines(Charsets.UTF_8).forEach { rawLine ->
        val line = rawLine.trim()
        if (line.isEmpty() || line.startsWith("#")) return@forEach
        val eq = line.indexOf('=')
        require(eq > 0) { "Malformed line in config/app.env: $line" }
        val key = line.substring(0, eq).trim()
        val value = line.substring(eq + 1).trim().trim('"', '\'')
        map[key] = value
    }
    return map
}

val appEnv = loadAppEnv()
fun envReq(key: String): String =
    appEnv[key] ?: error("Missing required key '$key' in config/app.env")

val pkgStandard = envReq("PKG")
val pkgDev = envReq("PKG_DEV")
val appNameStandard = envReq("APP_NAME")
val appNameDev = envReq("APP_NAME_DEV")
val portStandard = envReq("PORT").toInt()
val portDev = envReq("PORT_DEV").toInt()
val gatewayPortStandard = envReq("GATEWAY_PORT").toInt()
val gatewayPortDev = envReq("GATEWAY_PORT_DEV").toInt()
val oauthScheme = envReq("OAUTH_SCHEME")
val appVersionName = envReq("APP_VERSION_NAME")
val appVersionCode = envReq("APP_VERSION_CODE").toInt()
val coreVersion = envReq("CORE_VERSION")
val minApi = envReq("MIN_API").toInt()
val targetSdkVal = envReq("TARGET_SDK").toInt()

android {
    namespace = pkgStandard
    compileSdk = 34

    defaultConfig {
        applicationId = pkgStandard
        minSdk = minApi
        // targetSdk 28 is REQUIRED: Android 10+ W^X only permits direct exec() of binaries
        // from the app data directory (files/runtime/bin) when targetSdkVersion <= 28.
        @Suppress("ExpiredTargetSdkVersion")
        targetSdk = targetSdkVal
        versionCode = appVersionCode
        versionName = appVersionName

        ndk {
            abiFilters += listOf("arm64-v8a")
        }

        val slimApk = (project.findProperty("slimApk")?.toString()?.toBoolean() == true) ||
            (System.getenv("AGY_SLIM_APK") == "1")
        buildConfigField("boolean", "SLIM_APK", slimApk.toString())
        buildConfigField("int", "PORT_DEV", portDev.toString())
        buildConfigField("String", "CORE_VERSION", "\"$coreVersion\"")
        buildConfigField("String", "APP_VERSION_NAME", "\"$appVersionName\"")
        buildConfigField("int", "APP_VERSION_CODE", appVersionCode.toString())
        buildConfigField("String", "OAUTH_SCHEME", "\"$oauthScheme\"")
        buildConfigField("int", "MIN_API", minApi.toString())
        buildConfigField("int", "TARGET_SDK", targetSdkVal.toString())

        resValue("string", "oauth_scheme", oauthScheme)
    }

    flavorDimensions += "edition"
    productFlavors {
        create("standard") {
            dimension = "edition"
            applicationId = pkgStandard
            buildConfigField("int", "PORT", portStandard.toString())
            buildConfigField("int", "GATEWAY_PORT", gatewayPortStandard.toString())
            buildConfigField("String", "APP_NAME", "\"$appNameStandard\"")
            resValue("string", "app_name", appNameStandard)
            resValue("integer", "https_server_port", portStandard.toString())
            resValue("integer", "gateway_port", gatewayPortStandard.toString())
        }
        create("dev") {
            dimension = "edition"
            applicationId = pkgDev
            buildConfigField("int", "PORT", portDev.toString())
            buildConfigField("int", "GATEWAY_PORT", gatewayPortDev.toString())
            buildConfigField("String", "APP_NAME", "\"$appNameDev\"")
            resValue("string", "app_name", appNameDev)
            resValue("integer", "https_server_port", portDev.toString())
            resValue("integer", "gateway_port", gatewayPortDev.toString())
        }
    }

    signingConfigs {
        getByName("debug") {
            storeFile = rootProject.file("tools/debug.keystore")
            storePassword = "android"
            keyAlias = "androiddebugkey"
            keyPassword = "android"
            enableV1Signing = false
            enableV2Signing = true
            enableV3Signing = true
        }
        create("release") {
            val requireRelease = System.getenv("AGY_REQUIRE_RELEASE_KEYSTORE") == "1" ||
                System.getenv("AGY_SIGN_MODE")?.equals("release", ignoreCase = true) == true
            val envKsPath = System.getenv("AGY_KEYSTORE_PATH")?.trim().orEmpty()
            val envAlias = System.getenv("AGY_KEY_ALIAS")?.trim().orEmpty()
            val envStorePass = System.getenv("AGY_STORE_PASS")?.trim().orEmpty()
            val envKeyPass = System.getenv("AGY_KEY_PASS")?.trim().orEmpty()

            if (requireRelease) {
                if (envKsPath.isEmpty() || envAlias.isEmpty() || envStorePass.isEmpty() || envKeyPass.isEmpty()) {
                    error("AGY_REQUIRE_RELEASE_KEYSTORE/release mode requires AGY_KEYSTORE_PATH, AGY_KEY_ALIAS, AGY_STORE_PASS, and AGY_KEY_PASS")
                }
                if (File(envKsPath).name.equals("debug.keystore", ignoreCase = true)) {
                    error("Refusing to sign release build with debug.keystore: $envKsPath")
                }
                if (envAlias == "androiddebugkey" || envStorePass == "android" || envKeyPass == "android") {
                    error("Refusing to sign release build with default debug keystore credentials")
                }
                val ksFile = File(envKsPath)
                if (!ksFile.isFile) {
                    error("Release keystore does not exist: $envKsPath")
                }
                storeFile = ksFile
                storePassword = envStorePass
                keyAlias = envAlias
                keyPassword = envKeyPass
            } else {
                storeFile = File(envKsPath.ifEmpty { rootProject.file("tools/debug.keystore").absolutePath })
                storePassword = envStorePass.ifEmpty { "android" }
                keyAlias = envAlias.ifEmpty { "androiddebugkey" }
                keyPassword = envKeyPass.ifEmpty { "android" }
            }
            // APK Signature Scheme v2 + v3 only (minSdk 24+; matches SECURITY.md and 08_sign policy)
            enableV1Signing = false
            enableV2Signing = true
            enableV3Signing = true
        }
    }

    buildTypes {
        getByName("release") {
            isMinifyEnabled = false
            isShrinkResources = false
            signingConfig = signingConfigs.getByName("release")
        }
        getByName("debug") {
            isDebuggable = true
            signingConfig = signingConfigs.getByName("debug")
        }
    }

    buildFeatures {
        buildConfig = true
        resValues = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    sourceSets {
        getByName("main") {
            kotlin.srcDirs("src/main/kotlin")
            jniLibs.srcDirs("src/main/jniLibs")
            val slimApk = (project.findProperty("slimApk")?.toString()?.toBoolean() == true) ||
                (System.getenv("AGY_SLIM_APK") == "1")
            val slimAssets = rootProject.file("build/staging/assets-slim")
            val stagedAssets = rootProject.file("build/staging/assets")
            if (slimApk && slimAssets.isDirectory) {
                assets.setSrcDirs(listOf(slimAssets))
            } else if (stagedAssets.isDirectory) {
                // agy-build stage already copies app/src/main/assets/* into build/staging/assets/;
                // replace srcDirs so AGP mergeAssets never sees duplicate asset entries.
                assets.setSrcDirs(listOf(stagedAssets))
            } else {
                assets.setSrcDirs(listOf("src/main/assets"))
            }
        }
        getByName("test") {
            kotlin.srcDirs("src/test/kotlin")
        }
    }

    packaging {
        jniLibs {
            // Preserve extracted libagy_native.so layout matching android:extractNativeLibs="true"
            useLegacyPackaging = true
        }
        resources {
            excludes += setOf(
                "META-INF/AL2.0",
                "META-INF/LGPL2.1",
                "META-INF/*.kotlin_module",
            )
        }
    }

    testOptions {
        unitTests {
            isReturnDefaultValues = true
        }
    }

    lint {
        // targetSdk 28 is intentionally required for Android 10+ W^X direct exec() from app data dir.
        disable += "ExpiredTargetSdkVersion"
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
        jvmDefault.set(JvmDefaultMode.NO_COMPATIBILITY)
        freeCompilerArgs.add("-Xjsr305=strict")
    }
}

dependencies {
    // Zero-bloat dependency policy: pure Android Framework API 34 + Kotlin stdlib only.
    implementation("org.jetbrains.kotlin:kotlin-stdlib:2.5.0")

    // Pure-JVM unit testing (identical org.json runtime as Android framework)
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.jetbrains.kotlin:kotlin-test-junit:2.5.0")
    testImplementation("com.vaadin.external.google:android-json:0.0.20131108.vaadin1")
}
