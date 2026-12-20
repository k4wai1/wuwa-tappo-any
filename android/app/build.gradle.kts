plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.k4wai1.wuwatappo"
    compileSdk = 35
    buildToolsVersion = "35.0.0"

    defaultConfig {
        applicationId = "com.k4wai1.wuwatappo"
        minSdk = 24
        targetSdk = 34
        versionCode = 2
        versionName = "1.0.6"
    }

    // Firma única y compartida (commiteada en android/keystore/): CI y builds
    // locales generan el mismo certificado, así los APK son actualizables
    // entre sí sin desinstalar. Es una clave de desarrollo, no de producción.
    signingConfigs {
        create("shared") {
            storeFile = rootProject.file("keystore/wuwa-debug.keystore")
            storePassword = "android"
            keyAlias = "wuwa-debug"
            keyPassword = "android"
        }
    }

    buildTypes {
        debug {
            signingConfig = signingConfigs.getByName("shared")
        }
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.getByName("shared")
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
    implementation(mapOf("name" to "wuwatappo", "ext" to "aar"))
}
