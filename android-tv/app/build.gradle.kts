import java.io.File

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

// The TV web UI is built by ../tv-web (pnpm build). Copy its dist into assets
// before every Android build so the APK always contains the current UI.
val tvWebDist = rootProject.file("../tv-web/dist")
val tvWebAssets = file("src/main/assets/tv-web")

tasks.register<Copy>("syncTvWebAssets") {
    from(tvWebDist)
    into(tvWebAssets)
    eachFile {
        // Vite emits UTF-8 names only; keep paths WebView-friendly.
        path = path.replace('\\', '/')
    }
}

tasks.named("preBuild") {
    dependsOn("syncTvWebAssets")
}

android {
    namespace = "com.dtv.tv"
    compileSdk = 34

    defaultConfig {
        applicationId = "com.dtv.tv"
        minSdk = 23
        targetSdk = 34
        versionCode = 1
        versionName = "0.1.0"
        ndk {
            abiFilters += listOf("armeabi-v7a", "arm64-v8a")
        }
    }

    buildFeatures {
        buildConfig = true
    }

    buildTypes {
        getByName("release") {
            isMinifyEnabled = false
            isShrinkResources = false
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }
}

dependencies {
    // Native FLV/HLS playback bypasses the old system WebView decoder on TV boxes.
    implementation("org.videolan.android:libvlc-all:3.6.5")

    // The gomobile-generated AAR is optional at compile time: MainActivity
    // loads it reflectively so the shell can be built before the binding is
    // generated. Put it at app/libs/dtvbridge.aar for a runnable APK.
    val binding = file("libs/dtvbridge.aar")
    if (binding.exists()) {
        implementation(files(binding))
    }
}
