package app.rulunchic.ration

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.view.View
import android.webkit.JavascriptInterface
import android.webkit.WebView
import androidx.activity.enableEdgeToEdge
import androidx.core.content.FileProvider
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL

class MainActivity : TauriActivity() {
    private var appWebView: WebView? = null
    @Volatile
    private var downloading = false
    private var pendingApk: File? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        val content = findViewById<View>(android.R.id.content)
        ViewCompat.setOnApplyWindowInsetsListener(content) { view, windowInsets ->
            val insets = windowInsets.getInsets(
                WindowInsetsCompat.Type.systemBars() or
                    WindowInsetsCompat.Type.displayCutout() or
                    WindowInsetsCompat.Type.ime()
            )
            view.setPadding(insets.left, insets.top, insets.right, insets.bottom)
            WindowInsetsCompat.CONSUMED
        }
        ViewCompat.requestApplyInsets(content)
    }

    override fun onWebViewCreate(webView: WebView) {
        super.onWebViewCreate(webView)
        appWebView = webView
        webView.addJavascriptInterface(UpdaterBridge(), "RationUpdater")
    }

    override fun onResume() {
        super.onResume()
        val apk = pendingApk ?: return
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O || packageManager.canRequestPackageInstalls()) {
            pendingApk = null
            if (apk.isFile) {
                launchInstaller(apk)
            }
        }
    }

    private fun notifyJs(state: String, detail: String = "") {
        val safeDetail = detail.replace("\\", "\\\\").replace("'", "\\'").replace("\n", " ")
        runOnUiThread {
            appWebView?.evaluateJavascript(
                "window.__rationUpdateStatus && window.__rationUpdateStatus('$state', '$safeDetail')",
                null
            )
        }
    }

    private fun launchInstaller(apkFile: File) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !packageManager.canRequestPackageInstalls()) {
            pendingApk = apkFile
            notifyJs("permission", "")
            val intent = Intent(
                Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                Uri.parse("package:$packageName")
            )
            startActivity(intent)
            return
        }
        try {
            val uri = FileProvider.getUriForFile(this, "$packageName.fileprovider", apkFile)
            val intent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(uri, "application/vnd.android.package-archive")
                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            notifyJs("installing", "")
            startActivity(intent)
        } catch (e: Exception) {
            notifyJs("error", "Не удалось открыть установщик Android.")
        }
    }

    inner class UpdaterBridge {
        @JavascriptInterface
        fun install(downloadUrl: String) {
            val prefix = "https://github.com/Rulunchic/calorie-tracker/releases/download/"
            if (!downloadUrl.startsWith(prefix) || !downloadUrl.lowercase().endsWith(".apk")) {
                notifyJs("error", "Некорректная ссылка на обновление.")
                return
            }
            if (downloading) return
            downloading = true
            notifyJs("downloading", "0")

            Thread {
                val tmp = File(cacheDir, "update.apk.part")
                val target = File(cacheDir, "update.apk")
                try {
                    var currentUrl = downloadUrl
                    var conn: HttpURLConnection? = null
                    for (hop in 0 until 6) {
                        val c = (URL(currentUrl).openConnection() as HttpURLConnection).apply {
                            instanceFollowRedirects = false
                            connectTimeout = 15000
                            readTimeout = 30000
                            setRequestProperty("User-Agent", "Ration-Updater")
                        }
                        val code = c.responseCode
                        if (code in 300..399) {
                            val loc = c.getHeaderField("Location")
                            c.disconnect()
                            if (loc.isNullOrBlank()) throw Exception("Пустой редирект")
                            currentUrl = URL(URL(currentUrl), loc).toString()
                            continue
                        }
                        conn = c
                        break
                    }
                    val connection = conn ?: throw Exception("Слишком много перенаправлений")
                    try {
                        if (connection.responseCode != HttpURLConnection.HTTP_OK) {
                            throw Exception("Сервер вернул код ${connection.responseCode}")
                        }
                        val total = connection.contentLengthLong
                        var readTotal = 0L
                        var lastPercent = -1
                        connection.inputStream.use { input ->
                            FileOutputStream(tmp).use { output ->
                                val buf = ByteArray(32 * 1024)
                                while (true) {
                                    val n = input.read(buf)
                                    if (n <= 0) break
                                    output.write(buf, 0, n)
                                    readTotal += n
                                    if (total > 0) {
                                        val pct = ((readTotal * 100) / total).toInt().coerceIn(0, 100)
                                        if (pct != lastPercent && (pct - lastPercent >= 3 || pct == 100)) {
                                            lastPercent = pct
                                            notifyJs("downloading", pct.toString())
                                        }
                                    }
                                }
                            }
                        }
                        if (readTotal < 100_000) {
                            throw Exception("Файл обновления повреждён")
                        }
                        if (target.exists()) target.delete()
                        if (!tmp.renameTo(target)) {
                            tmp.copyTo(target, overwrite = true)
                            tmp.delete()
                        }
                        runOnUiThread { launchInstaller(target) }
                    } finally {
                        connection.disconnect()
                    }
                } catch (e: Exception) {
                    tmp.delete()
                    notifyJs("error", "Не удалось загрузить обновление. Проверьте интернет.")
                } finally {
                    downloading = false
                }
            }.start()
        }
    }
}
