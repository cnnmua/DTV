package com.dtv.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.Log
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.webkit.JavascriptInterface
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.Toast
import org.videolan.libvlc.LibVLC
import org.videolan.libvlc.Media
import org.videolan.libvlc.MediaPlayer
import org.videolan.libvlc.util.VLCVideoLayout
import java.io.File
import java.io.FileOutputStream
import java.lang.reflect.InvocationTargetException

/**
 * Android TV shell for DTV.
 *
 * The Go platform logic runs in-process through the gomobile-generated AAR and
 * serves a TV-optimised web UI on 127.0.0.1. The web UI owns navigation and
 * overlays; video is handed to libVLC so old system WebViews do not become
 * the decoder bottleneck.
 */
class MainActivity : Activity() {

    private lateinit var webView: WebView
    private lateinit var videoLayout: VLCVideoLayout
    private var baseUrl = "http://127.0.0.1:8787/"
    private var libVLC: LibVLC? = null
    private var nativePlayer: MediaPlayer? = null
    private var nativeMedia: Media? = null
    private var nativeVideoActive = false
    private var nativePaused = false
    private val mainHandler = Handler(Looper.getMainLooper())
    private var nativeWatchdog: Runnable? = null
    private var lastNativePosition = -1L
    private var nativeStallChecks = 0
    private var lastVideoEvent = ""

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        videoLayout = VLCVideoLayout(this).apply {
            visibility = View.GONE
            isFocusable = false
        }
        webView = WebView(this).apply {
            setBackgroundColor(Color.TRANSPARENT)
            configure()
        }
        setContentView(
            FrameLayout(this).apply {
                addView(videoLayout, FrameLayout.LayoutParams(
                    FrameLayout.LayoutParams.MATCH_PARENT,
                    FrameLayout.LayoutParams.MATCH_PARENT,
                ))
                addView(webView, FrameLayout.LayoutParams(
                    FrameLayout.LayoutParams.MATCH_PARENT,
                    FrameLayout.LayoutParams.MATCH_PARENT,
                ))
            },
        )

        try {
            startBridge()
            webView.loadUrl(baseUrl)
        } catch (error: Exception) {
            Log.e(TAG, "failed to start DTV bridge", error)
            Toast.makeText(this, "TV bridge 启动失败：${error.message}", Toast.LENGTH_LONG).show()
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun WebView.configure() {
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.databaseEnabled = true
        settings.mediaPlaybackRequiresUserGesture = false
        settings.allowFileAccess = false
        settings.allowContentAccess = false
        settings.cacheMode = WebSettings.LOAD_DEFAULT
        settings.userAgentString = "$settings.userAgentString DTV-TV/0.1"
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            settings.mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
        }
        isFocusable = true
        isFocusableInTouchMode = true
        requestFocus()

        addJavascriptInterface(JsBridge(), "DtvTVNative")
        webViewClient = object : WebViewClient() {
            override fun onPageFinished(view: WebView?, url: String?) {
                view?.evaluateJavascript(INJECT_JS, null)
            }
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.KITKAT) {
            WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
        }
    }

    private inner class JsBridge {
        @JavascriptInterface
        fun exit() {
            finish()
        }

        @JavascriptInterface
        fun notifyRoute(route: String) {
            Log.d(TAG, "route: $route")
        }

        @JavascriptInterface
        fun playVideo(url: String, format: String, platform: String?) {
            mainHandler.post { startNativeVideo(url, format, platform) }
        }

        @JavascriptInterface
        fun stopVideo() {
            mainHandler.post { stopNativeVideo(emit = false) }
        }

        @JavascriptInterface
        fun pauseVideo() {
            mainHandler.post {
                nativePlayer?.pause()
                nativePaused = true
            }
        }

        @JavascriptInterface
        fun resumeVideo() {
            mainHandler.post {
                nativePlayer?.play()
                nativePaused = false
            }
        }

        @JavascriptInterface
        fun videoBackend(): String = "libvlc"
    }

    private fun ensureLibVlc(): LibVLC {
        libVLC?.let { return it }
        val options = arrayListOf(
            "--no-video-title-show",
            "--avcodec-hw=mediacodec",
            "--network-caching=500",
            "--live-caching=500",
            "--file-caching=500",
        )
        val created = LibVLC(applicationContext, options)
        libVLC = created
        return created
    }

    private fun requestHeaders(platform: String?, url: String): Pair<String, String> {
        val source = platform?.takeIf { it.isNotBlank() }?.lowercase() ?: inferPlatform(url)
        val referer = when (source) {
            "huya" -> "https://www.huya.com/"
            "bilibili" -> "https://live.bilibili.com/"
            "douyin" -> "https://live.douyin.com/"
            "douyu" -> "https://www.douyu.com/"
            else -> ""
        }
        val userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
            "(KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36"
        return userAgent to referer
    }

    private fun inferPlatform(url: String): String {
        val lower = url.lowercase()
        return when {
            "huya" in lower -> "huya"
            "bilibili" in lower -> "bilibili"
            "douyin" in lower -> "douyin"
            "douyu" in lower -> "douyu"
            else -> ""
        }
    }

    private fun startNativeVideo(url: String, format: String, platform: String?) {
        stopNativeVideo(emit = false)
        nativeVideoActive = true
        nativePaused = false
        videoLayout.visibility = View.VISIBLE
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        emitVideoEvent("loading")
        try {
            val vlc = ensureLibVlc()
            val player = MediaPlayer(vlc)
            nativePlayer = player
            player.attachViews(videoLayout, null, false, false)
            player.setVideoScale(MediaPlayer.ScaleType.SURFACE_BEST_FIT)
            player.setEventListener(MediaPlayer.EventListener { event ->
                when (event.type) {
                    MediaPlayer.Event.Buffering -> emitVideoEvent("buffering")
                    MediaPlayer.Event.Playing -> emitVideoEvent("playing")
                    MediaPlayer.Event.Paused -> emitVideoEvent("paused")
                    MediaPlayer.Event.EncounteredError -> emitVideoEvent("error")
                    MediaPlayer.Event.EndReached -> emitVideoEvent("ended")
                    else -> Unit
                }
            })

            val media = Media(vlc, Uri.parse(url))
            media.setHWDecoderEnabled(true, false)
            media.addOption(":network-caching=500")
            media.addOption(":live-caching=500")
            val (userAgent, referer) = requestHeaders(platform, url)
            media.addOption(":http-user-agent=$userAgent")
            if (referer.isNotBlank()) media.addOption(":http-referrer=$referer")
            nativeMedia = media
            player.media = media
            player.play()
            startNativeWatchdog(player)
            Log.i(TAG, "native video started ($format)")
        } catch (error: Exception) {
            Log.e(TAG, "native video start failed", error)
            emitVideoEvent("error")
        }
    }

    private fun stopNativeVideo(emit: Boolean = true) {
        stopNativeWatchdog()
        nativePlayer?.stop()
        nativePlayer?.detachViews()
        nativePlayer?.release()
        nativePlayer = null
        nativeMedia?.release()
        nativeMedia = null
        nativeVideoActive = false
        nativePaused = false
        videoLayout.visibility = View.GONE
        window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (emit) emitVideoEvent("stopped")
    }

    private fun startNativeWatchdog(player: MediaPlayer) {
        stopNativeWatchdog()
        lastNativePosition = -1L
        nativeStallChecks = 0
        val check = object : Runnable {
            override fun run() {
                if (nativePlayer !== player || !nativeVideoActive) return
                if (player.isPlaying) {
                    if (lastVideoEvent != "playing") emitVideoEvent("playing")
                } else {
                    mainHandler.postDelayed(this, 2000)
                    return
                }
                val position = player.time
                if (position <= 0L) {
                    mainHandler.postDelayed(this, 2000)
                    return
                }
                if (lastNativePosition >= 0 && kotlin.math.abs(position - lastNativePosition) < 200) {
                    nativeStallChecks += 1
                } else {
                    nativeStallChecks = 0
                }
                lastNativePosition = position
                if (nativeStallChecks >= 3) {
                    nativeStallChecks = 0
                    emitVideoEvent("stalled")
                }
                mainHandler.postDelayed(this, 2000)
            }
        }
        nativeWatchdog = check
        mainHandler.postDelayed(check, 2000)
    }

    private fun stopNativeWatchdog() {
        nativeWatchdog?.let { mainHandler.removeCallbacks(it) }
        nativeWatchdog = null
    }

    private fun emitVideoEvent(type: String) {
        if (type == lastVideoEvent && type != "stalled") return
        lastVideoEvent = type
        webView.evaluateJavascript(
            "window.DtvTVVideoListener && window.DtvTVVideoListener('$type');",
            null,
        )
    }

    private fun startBridge() {
        val files = File(filesDir, "tv-web")
        copyAssets("tv-web", files)

        val config = File(filesDir, "config").apply { mkdirs() }
        val cache = File(filesDir, "cache").apply { mkdirs() }
        callStatic("setEnv", arrayOf(String::class.java, String::class.java),
            "XDG_CONFIG_HOME", config.absolutePath)
        callStatic("setEnv", arrayOf(String::class.java, String::class.java),
            "XDG_CACHE_HOME", cache.absolutePath)
        callStatic("setAssetDir", arrayOf(String::class.java), files.absolutePath)

        var bound = 0L
        var lastError: Exception? = null
        for (candidate in listOf(8787L, 8788L, 0L)) {
            try {
                bound = callStatic("start", arrayOf(java.lang.Long.TYPE), candidate) as Long
                if (bound > 0) break
            } catch (error: Exception) {
                lastError = error
                Log.w(TAG, "port $candidate unavailable", error)
            }
        }
        if (bound <= 0) throw lastError ?: IllegalStateException("bridge did not start")
        baseUrl = "http://127.0.0.1:$bound/"
        Log.i(TAG, "DTV TV bridge at $baseUrl")
    }

    private fun copyAssets(assetPath: String, target: File) {
        val entries = assets.list(assetPath).orEmpty()
        if (entries.isEmpty()) {
            target.parentFile?.mkdirs()
            assets.open(assetPath).use { input ->
                FileOutputStream(target).use { output -> input.copyTo(output) }
            }
            return
        }
        target.mkdirs()
        entries.forEach { name -> copyAssets("$assetPath/$name", File(target, name)) }
    }

    private fun callStatic(name: String, types: Array<Class<*>>, vararg args: Any?): Any? {
        return try {
            bindingClass().getMethod(name, *types).invoke(null, *args)
        } catch (error: InvocationTargetException) {
            throw error.targetException ?: error
        }
    }

    private fun bindingClass(): Class<*> {
        bindingClassCache?.let { return it }
        val candidates = listOf(
            "com.dtv.tv.tvbind.Tvbind",
            "com.dtv.android.tvbind.Tvbind",
            "org.golang.dtv.tvbind.Tvbind",
            "org.golang.mobile.tvbind.Tvbind",
        )
        for (name in candidates) {
            try {
                val found = Class.forName(name)
                bindingClassCache = found
                return found
            } catch (_: ClassNotFoundException) {
                // try next package prefix
            }
        }
        throw IllegalStateException(
            "gomobile binding class missing; run gomobile bind -javapkg com.dtv.tv ./tvbind",
        )
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        if (event.action == KeyEvent.ACTION_DOWN) {
            val key = when (event.keyCode) {
                KeyEvent.KEYCODE_DPAD_LEFT -> "ArrowLeft"
                KeyEvent.KEYCODE_DPAD_RIGHT -> "ArrowRight"
                KeyEvent.KEYCODE_DPAD_UP -> "ArrowUp"
                KeyEvent.KEYCODE_DPAD_DOWN -> "ArrowDown"
                KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER -> "Enter"
                KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> " "
                else -> null
            }
            if (key != null) {
                webView.evaluateJavascript(jsKey(key), null)
                return true
            }
        }
        return super.dispatchKeyEvent(event)
    }

    override fun onBackPressed() {
        // Let the web UI decide: close the search overlay / leave the player /
        // go back to the home row. Native exit is only called from the UI.
        webView.evaluateJavascript(jsKey("Escape"), null)
    }

    private fun jsKey(key: String): String {
        val escaped = key.replace("\\", "\\\\").replace("'", "\\'")
        // A synthetic KeyboardEvent does not trigger the browser's default action
        // ("click the focused button"), so Enter needs an explicit click. Dispatch
        // the event first: search overlays handle Enter themselves and call
        // preventDefault(), in which case we must not click a second time.
        if (key == "Enter") {
            return """
                (function () {
                  var event = new KeyboardEvent('keydown', {
                    key: 'Enter', bubbles: true, cancelable: true, keyCode: 13, which: 13
                  });
                  document.dispatchEvent(event);
                  if (!event.defaultPrevented) {
                    var active = document.activeElement;
                    if (active && typeof active.click === 'function') active.click();
                  }
                })();
            """.trimIndent()
        }
        return "document.dispatchEvent(new KeyboardEvent('keydown',{key:'$escaped',bubbles:true}));"
    }

    override fun onPause() {
        stopNativeVideo(emit = false)
        super.onPause()
    }

    override fun onDestroy() {
        stopNativeVideo(emit = false)
        libVLC?.release()
        libVLC = null
        try {
            callStatic("stop", emptyArray())
        } catch (error: Exception) {
            Log.w(TAG, "bridge stop failed", error)
        }
        super.onDestroy()
    }

    companion object {
        private const val TAG = "DtvTV"
        private var bindingClassCache: Class<*>? = null
        private const val INJECT_JS = """
            window.DtvTV = {
              exit: function () { DtvTVNative.exit(); },
              notifyRoute: function (route) { DtvTVNative.notifyRoute(route); },
              playVideo: function (url, format, platform) { DtvTVNative.playVideo(url, format || 'hls', platform || ''); },
              stopVideo: function () { DtvTVNative.stopVideo(); },
              pauseVideo: function () { DtvTVNative.pauseVideo(); },
              resumeVideo: function () { DtvTVNative.resumeVideo(); },
              videoBackend: function () { return DtvTVNative.videoBackend(); }
            };
        """
    }
}
