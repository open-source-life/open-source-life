plugins { id("com.android.application") }

android {
    namespace = "com.opensourcelife.mobile"
    compileSdk = 37
    defaultConfig {
        applicationId = "com.opensourcelife.mobile"
        minSdk = 26
        targetSdk = 36
        versionCode = 1
        versionName = "0.1.0"
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    buildFeatures { viewBinding = true }
    packaging {
        jniLibs {
            useLegacyPackaging = true
        }
    }
    testOptions { unitTests.isIncludeAndroidResources = true }
    signingConfigs {
        val keyFile = providers.environmentVariable("OSL_ANDROID_KEYSTORE").orNull
        if (keyFile != null) create("personal") {
            storeFile = file(keyFile)
            storePassword = providers.environmentVariable("OSL_ANDROID_STORE_PASSWORD").orNull
            keyAlias = providers.environmentVariable("OSL_ANDROID_KEY_ALIAS").getOrElse("osl")
            keyPassword = providers.environmentVariable("OSL_ANDROID_KEY_PASSWORD").orNull ?: storePassword
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.findByName("personal")
        }
    }
}

dependencies {
    implementation("androidx.activity:activity-ktx:1.12.1")
    implementation("com.google.android.material:material:1.14.0")
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.robolectric:robolectric:4.14.1")
    testImplementation("androidx.test:core:1.6.1")
}
