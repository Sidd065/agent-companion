plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

// A build to try before a release can carry its own version: -PappVersionCode=29 -PappVersionName=0.6.12-rc1
val appVersionCode = (findProperty("appVersionCode") as String?)?.toInt() ?: 29
val appVersionName = (findProperty("appVersionName") as String?) ?: "0.6.12"

android {
    namespace = "io.github.sidd065.agentcompanion"
    compileSdk {
        version = release(37) {
            minorApiLevel = 2
        }
    }

    defaultConfig {
        applicationId = "io.github.sidd065.agentcompanion"
        minSdk = 28
        targetSdk = 36
        versionCode = appVersionCode
        versionName = appVersionName
        ndk { abiFilters += listOf("arm64-v8a", "x86_64") }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            // Personal sideload build: signed with the local debug key so it can replace a debug install in place.
            signingConfig = signingConfigs.getByName("debug")
        }
        debug {
            // No applicationIdSuffix: Firebase is registered for the release package only.
            versionNameSuffix = "-debug"
        }
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    packaging {
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }

    testOptions {
        unitTests.isReturnDefaultValues = true
        unitTests.isIncludeAndroidResources = true
    }
}

// The tests' temporary files stay out of /tmp. For every run the screen tests unpack a graphics library of
// 200 MB into the temporary folder, and a run that is killed leaves it there. Where /tmp is a RAM disk with a
// limit per user (Ubuntu), the next run then fails before its first test with "Unable to load Robolectric
// native runtime library" (Disk quota exceeded), for a reason that has nothing to do with the app.
tasks.withType<Test>().configureEach {
    val tmp = layout.buildDirectory.dir("test-tmp").get().asFile
    doFirst {
        tmp.deleteRecursively()
        tmp.mkdirs()
    }
    systemProperty("java.io.tmpdir", tmp.absolutePath)
}

dependencies {
    implementation(project(":terminal"))

    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.lifecycle.service)
    implementation(libs.androidx.lifecycle.process)
    implementation(libs.androidx.datastore.preferences)
    implementation(libs.androidx.navigation.compose)

    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.ui.graphics)
    implementation(libs.androidx.compose.ui.tooling.preview)
    implementation(libs.androidx.compose.material3)
    implementation(libs.androidx.compose.material.icons.extended)
    debugImplementation(libs.androidx.compose.ui.tooling)

    implementation(libs.okhttp)
    implementation(libs.kotlinx.serialization.json)
    implementation(libs.kotlinx.coroutines.android)
    implementation(libs.coil.compose)
    implementation(libs.coil.network.okhttp)
    implementation(libs.markdown.m3)
    implementation(libs.markdown.code)
    implementation(platform(libs.firebase.bom))
    implementation(libs.firebase.messaging)
    // Firebase drags in an ancient androidx.fragment; the Activity Result API needs >= 1.3.
    implementation(libs.androidx.fragment)
    implementation(libs.tink.android)
    implementation(libs.code.scanner)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(libs.robolectric)
    testImplementation(libs.androidx.test.core)
    testImplementation("androidx.compose.ui:ui-test-junit4")
    debugImplementation("androidx.compose.ui:ui-test-manifest")
    // Support JDK 25 bytecode (major version 69) in Robolectric instrumentation.
    testImplementation("org.ow2.asm:asm:9.9")
    testImplementation("org.ow2.asm:asm-commons:9.9")
    testImplementation("org.ow2.asm:asm-tree:9.9")
    testImplementation("org.ow2.asm:asm-util:9.9")
    testImplementation("org.ow2.asm:asm-analysis:9.9")
}
