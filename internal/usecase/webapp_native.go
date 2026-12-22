package usecase

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// webRuntimeSourceForProject renders the runtime with the project's
// capability bridge, OTA configuration and build profile. The
// bridge object is only attached when at least one capability is
// declared in tamk.config: denied by default means the JavaScript
// interface does not exist at all, not that it exists and refuses.
func webRuntimeSourceForProject(project *entity.Project, webURL, authReturnURL string, encrypted bool, key []byte, profile entity.ResolvedBuildProfile) string {
	source := webRuntimeSource(project.PackageName, webURL, authReturnURL, project.WebMode == entity.WebContentExternal, encrypted, key)
	capabilities := make([]string, 0, len(project.Capabilities))
	for _, capability := range project.Capabilities {
		capabilities = append(capabilities, string(capability))
	}
	profileJSON, _ := json.Marshal(map[string]interface{}{
		"name":          profile.Name,
		"apiUrl":        profile.APIURL,
		"applicationId": project.PackageName + profile.PackageSuffix,
		"versionName":   project.Version + profile.VersionNameSuffix,
		"debug":         profile.Debug,
	})
	capabilitiesJSON, _ := json.Marshal(capabilities)
	otaURL, otaKey, otaChannel := "", "", "production"
	otaRuntime := 1
	if project.OTA != nil {
		otaURL = project.OTA.UpdateURL
		otaKey = project.OTA.PublicKey
		if project.OTA.Channel != "" {
			otaChannel = project.OTA.Channel
		}
		if project.OTA.RuntimeVersion > 0 {
			otaRuntime = project.OTA.RuntimeVersion
		}
	}
	replacer := strings.NewReplacer(
		"__PROFILE_JSON__", kotlinStringEscap.Replace(string(profileJSON)),
		"__CAPABILITIES_JSON__", kotlinStringEscap.Replace(string(capabilitiesJSON)),
		"__OTA_URL__", kotlinStringEscap.Replace(otaURL),
		"__OTA_KEY__", kotlinStringEscap.Replace(otaKey),
		"__OTA_CHANNEL__", kotlinStringEscap.Replace(otaChannel),
		"__OTA_RUNTIME__", strconv.Itoa(otaRuntime),
		"__DEBUG_BUILD__", strconv.FormatBool(profile.Debug),
		"__NATIVE_METHODS__", nativeBridgeMethods(project),
	)
	return replacer.Replace(source)
}

func nativeBridgeMethods(project *entity.Project) string {
	var methods []string
	if project.HasCapability(entity.CapabilityShare) {
		methods = append(methods, `
        @JavascriptInterface
        fun share(text: String, title: String): String {
            if (!originAllowed()) return denied()
            return try {
                val intent = Intent(Intent.ACTION_SEND)
                intent.type = "text/plain"
                intent.putExtra(Intent.EXTRA_TEXT, text.take(10000))
                if (title.isNotEmpty()) intent.putExtra(Intent.EXTRA_SUBJECT, title.take(200))
                activity.runOnUiThread {
                    activity.startActivity(Intent.createChooser(intent, title.ifEmpty { "Share" }))
                }
                ok()
            } catch (e: Exception) { failure(e) }
        }`)
	}
	if project.HasCapability(entity.CapabilityClipboard) {
		methods = append(methods, `
        @JavascriptInterface
        fun clipboardWrite(text: String): String {
            if (!originAllowed()) return denied()
            return try {
                val manager = activity.getSystemService(Context.CLIPBOARD_SERVICE)
                    as android.content.ClipboardManager
                manager.setPrimaryClip(
                    android.content.ClipData.newPlainText("tamk", text.take(100000)))
                ok()
            } catch (e: Exception) { failure(e) }
        }

        @JavascriptInterface
        fun clipboardRead(): String {
            if (!originAllowed()) return denied()
            return try {
                val manager = activity.getSystemService(Context.CLIPBOARD_SERVICE)
                    as android.content.ClipboardManager
                val text = manager.primaryClip?.getItemAt(0)
                    ?.coerceToText(activity)?.toString() ?: ""
                JSONObject().put("ok", true).put("text", text).toString()
            } catch (e: Exception) { failure(e) }
        }`)
	}
	if project.HasCapability(entity.CapabilityVibrate) {
		methods = append(methods, `
        @JavascriptInterface
        fun vibrate(milliseconds: Int): String {
            if (!originAllowed()) return denied()
            return try {
                val duration = milliseconds.coerceIn(1, 2000).toLong()
                if (Build.VERSION.SDK_INT >= 31) {
                    val manager = activity.getSystemService(Context.VIBRATOR_MANAGER_SERVICE)
                        as android.os.VibratorManager
                    manager.defaultVibrator.vibrate(
                        android.os.VibrationEffect.createOneShot(
                            duration, android.os.VibrationEffect.DEFAULT_AMPLITUDE))
                } else if (Build.VERSION.SDK_INT >= 26) {
                    @Suppress("DEPRECATION")
                    val vibrator = activity.getSystemService(Context.VIBRATOR_SERVICE)
                        as android.os.Vibrator
                    vibrator.vibrate(android.os.VibrationEffect.createOneShot(
                        duration, android.os.VibrationEffect.DEFAULT_AMPLITUDE))
                } else {
                    @Suppress("DEPRECATION")
                    val vibrator = activity.getSystemService(Context.VIBRATOR_SERVICE)
                        as android.os.Vibrator
                    @Suppress("DEPRECATION")
                    vibrator.vibrate(duration)
                }
                ok()
            } catch (e: Exception) { failure(e) }
        }`)
	}
	if project.HasCapability(entity.CapabilityDeviceInfo) {
		methods = append(methods, `
        @JavascriptInterface
        fun deviceInfo(): String {
            if (!originAllowed()) return denied()
            return try {
                val info = activity.packageManager.getPackageInfo(activity.packageName, 0)
                JSONObject()
                    .put("ok", true)
                    .put("manufacturer", Build.MANUFACTURER)
                    .put("model", Build.MODEL)
                    .put("androidSdk", Build.VERSION.SDK_INT)
                    .put("packageName", activity.packageName)
                    .put("versionName", info.versionName ?: "")
                    .toString()
            } catch (e: Exception) { failure(e) }
        }`)
	}
	if project.HasCapability(entity.CapabilitySecureStorage) {
		methods = append(methods, `
        @JavascriptInterface
        fun secureSet(key: String, value: String): String {
            if (!originAllowed()) return denied()
            return try {
                if (!validSecureKey(key) || value.length > 65536) {
                    return failure(IllegalArgumentException("invalid key or value too large"))
                }
                val cipher = Cipher.getInstance("AES/GCM/NoPadding")
                cipher.init(Cipher.ENCRYPT_MODE, secureKey())
                val sealed = cipher.iv + cipher.doFinal(value.toByteArray(Charsets.UTF_8))
                activity.getSharedPreferences("tamk-secure", Context.MODE_PRIVATE)
                    .edit()
                    .putString(key, android.util.Base64.encodeToString(
                        sealed, android.util.Base64.NO_WRAP))
                    .apply()
                ok()
            } catch (e: Exception) { failure(e) }
        }

        @JavascriptInterface
        fun secureGet(key: String): String {
            if (!originAllowed()) return denied()
            return try {
                if (!validSecureKey(key)) {
                    return failure(IllegalArgumentException("invalid key"))
                }
                val stored = activity.getSharedPreferences("tamk-secure", Context.MODE_PRIVATE)
                    .getString(key, null)
                    ?: return JSONObject().put("ok", true).put("value", JSONObject.NULL).toString()
                val sealed = android.util.Base64.decode(stored, android.util.Base64.NO_WRAP)
                if (sealed.size <= 12) return failure(IllegalStateException("stored value is corrupt"))
                val cipher = Cipher.getInstance("AES/GCM/NoPadding")
                cipher.init(Cipher.DECRYPT_MODE, secureKey(),
                    GCMParameterSpec(128, sealed.copyOfRange(0, 12)))
                val plain = cipher.doFinal(sealed.copyOfRange(12, sealed.size))
                JSONObject().put("ok", true)
                    .put("value", String(plain, Charsets.UTF_8)).toString()
            } catch (e: Exception) { failure(e) }
        }

        @JavascriptInterface
        fun secureRemove(key: String): String {
            if (!originAllowed()) return denied()
            return try {
                if (!validSecureKey(key)) {
                    return failure(IllegalArgumentException("invalid key"))
                }
                activity.getSharedPreferences("tamk-secure", Context.MODE_PRIVATE)
                    .edit().remove(key).apply()
                ok()
            } catch (e: Exception) { failure(e) }
        }

        private fun validSecureKey(key: String): Boolean {
            return key.length in 1..128 && key.all {
                it.isLetterOrDigit() || it == '.' || it == '_' || it == '-'
            }
        }

        private fun secureKey(): javax.crypto.SecretKey {
            val store = java.security.KeyStore.getInstance("AndroidKeyStore")
            store.load(null)
            val existing = store.getKey("tamk-secure-storage", null)
            if (existing is javax.crypto.SecretKey) return existing
            val generator = javax.crypto.KeyGenerator.getInstance(
                android.security.keystore.KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
            generator.init(
                android.security.keystore.KeyGenParameterSpec.Builder(
                    "tamk-secure-storage",
                    android.security.keystore.KeyProperties.PURPOSE_ENCRYPT or
                        android.security.keystore.KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(android.security.keystore.KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(
                        android.security.keystore.KeyProperties.ENCRYPTION_PADDING_NONE)
                    .build())
            return generator.generateKey()
        }`)
	}
	return strings.Join(methods, "\n")
}
