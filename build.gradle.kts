// Top-level Gradle build file for Paragrav (Kotlin + Rust + Go).
plugins {
    id("com.android.application") version "8.13.2" apply false
    id("org.jetbrains.kotlin.android") version "2.1.0" apply false
}

tasks.register<Delete>("cleanRootBuild") {
    delete(rootProject.layout.buildDirectory)
    delete(file("dist"))
}
