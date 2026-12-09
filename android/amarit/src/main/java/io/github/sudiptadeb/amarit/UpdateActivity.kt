package io.github.sudiptadeb.amarit

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.ClipDrawable
import android.graphics.drawable.ColorDrawable
import android.graphics.drawable.Drawable
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.LayerDrawable
import android.graphics.drawable.RippleDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.text.TextUtils
import android.transition.AutoTransition
import android.transition.TransitionManager
import android.util.Log
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowManager
import android.view.animation.DecelerateInterpolator
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.ScrollView
import android.widget.TextView
import java.io.File

/**
 * The default prompt: a bottom sheet over a translucent activity, started
 * from the notification or from [Updater.promptIfAvailable]. Install, Later,
 * or Skip this version; then the download with progress, then the
 * installer's own confirmation. Drawn from platform views alone, in the
 * system's light or dark theme with its accent colour where there is one.
 * An app that wants its own UI uses [Updater] directly and never sees this.
 */
class UpdateActivity : Activity() {
    private lateinit var updater: Updater
    private var decision: Decision? = null
    private var awaitingPermission = false
    private var dismissible = true
    private var closing = false
    private lateinit var p: Palette
    private lateinit var scrim: FrameLayout
    private lateinit var sheet: LinearLayout

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val u = Amarit.restore(this)
        if (u == null) {
            finish()
            return
        }
        updater = u
        p = Palette.of(this)
        val wanted = intent.getStringExtra(EXTRA_VERSION)
        val last = u.lastDecision
        if (last != null && last.update && (wanted == null || last.version == wanted)) {
            decision = last
            offer(last)
        } else {
            u.checkAsync { r ->
                val d = r.getOrNull()
                if (d == null || !d.update) {
                    if (d != null) toast(getString(R.string.amarit_up_to_date, u.config.project, u.installed.versionName))
                    finish()
                } else {
                    decision = d
                    offer(d)
                }
            }
        }
    }

    override fun onResume() {
        super.onResume()
        if (awaitingPermission) {
            awaitingPermission = false
            if (updater.canInstall()) decision?.let { downloadAndInstall(it) } else close()
        }
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (dismissible) close()
    }

    override fun finish() {
        super.finish()
        @Suppress("DEPRECATION")
        overridePendingTransition(0, 0)
    }

    private fun offer(d: Decision) {
        if (isFinishing) return
        val version = d.version ?: return finish()
        val asset = d.asset ?: return finish()
        val mandatory = d.release?.critical == true || d.belowFloor
        show {
            header(version, getString(R.string.amarit_size, "%.1f".format(asset.size / 1048576.0)))
            if (d.belowFloor) addView(banner(getString(R.string.amarit_unsupported)))
            else if (d.release?.critical == true) addView(banner(getString(R.string.amarit_critical)))
            d.manifest.notes?.let { addView(notes(it)) }
            addView(actions(button(R.string.amarit_later, false) { close() }, button(R.string.amarit_install, true) { startInstall(d) }))
            if (!mandatory) {
                addView(quiet(R.string.amarit_skip) {
                    updater.skip(version)
                    close()
                })
            }
        }
    }

    private fun startInstall(d: Decision) {
        if (!updater.hasInstallPermission()) {
            fail("the app does not declare android.permission.REQUEST_INSTALL_PACKAGES")
            return
        }
        if (updater.canInstall()) {
            downloadAndInstall(d)
            return
        }
        val version = d.version ?: return finish()
        show {
            header(version, getString(R.string.amarit_allow_title))
            addView(body(getString(R.string.amarit_allow_text, appLabel())))
            addView(actions(button(R.string.amarit_later, false) { close() }, button(R.string.amarit_continue, true) {
                awaitingPermission = true
                startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:$packageName")))
            }))
        }
    }

    private fun downloadAndInstall(d: Decision) {
        val version = d.version ?: return finish()
        val bar = progressBar()
        val done = text(13f, p.muted)
        val pct = text(13f, p.onSurface).apply { typeface = MEDIUM; gravity = Gravity.END }
        val status = text(15f, p.onSurface).apply { text = getString(R.string.amarit_downloading, version) }
        dismissible = false
        show {
            header(version, null)
            addView(status, lp(top = 20))
            addView(bar, lp(height = 6, top = 14))
            addView(LinearLayout(context).apply {
                addView(done, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                addView(pct)
            }, lp(top = 10, bottom = 8))
        }
        Thread({
            try {
                val file: File = updater.download(d) { got, total ->
                    runOnUiThread {
                        bar.setProgress((got * 1000 / total).toInt(), true)
                        done.text = getString(R.string.amarit_of, "%.1f".format(got / 1048576.0), "%.1f".format(total / 1048576.0))
                        pct.text = "${got * 100 / total}%"
                    }
                }
                runOnUiThread { status.text = getString(R.string.amarit_opening) }
                updater.install(file, d)
                runOnUiThread { finish() }
            } catch (e: Exception) {
                Log.w(Amarit.TAG, "update: $e")
                runOnUiThread { fail(e.message ?: e.toString()) }
            }
        }, "amarit-download").start()
    }

    private fun fail(why: String) {
        if (isFinishing) return
        dismissible = true
        show {
            addView(text(20f, p.error).apply { typeface = MEDIUM; text = getString(R.string.amarit_failed) }, lp(top = 4))
            addView(body(why))
            addView(actions(button(R.string.amarit_close, true) { close() }))
        }
    }

    // The sheet: built once, its content replaced for each step.

    private fun show(build: LinearLayout.() -> Unit) {
        if (!::sheet.isInitialized) {
            setUp()
            sheet.build()
            scrim.alpha = 0f
            sheet.visibility = View.INVISIBLE
            sheet.post {
                sheet.translationY = sheet.height.toFloat()
                sheet.visibility = View.VISIBLE
                scrim.animate().alpha(1f).setDuration(200).start()
                sheet.animate().translationY(0f).setDuration(320).setInterpolator(DecelerateInterpolator(2.5f)).start()
            }
            return
        }
        TransitionManager.beginDelayedTransition(sheet, AutoTransition().setDuration(180))
        while (sheet.childCount > 1) sheet.removeViewAt(1)
        sheet.build()
    }

    private fun close() {
        if (closing) return
        closing = true
        if (!::sheet.isInitialized) return finish()
        scrim.animate().alpha(0f).setDuration(180).start()
        sheet.animate().translationY(sheet.height.toFloat()).setDuration(200).withEndAction { finish() }.start()
    }

    @Suppress("DEPRECATION")
    private fun setUp() {
        window.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS)
        if (Build.VERSION.SDK_INT >= 30) window.setDecorFitsSystemWindows(false)
        if (Build.VERSION.SDK_INT >= 29) window.isNavigationBarContrastEnforced = false
        window.statusBarColor = Color.TRANSPARENT
        window.navigationBarColor = Color.TRANSPARENT
        var flags = View.SYSTEM_UI_FLAG_LAYOUT_STABLE or View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN or View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
        if (!p.dark) flags = flags or View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR
        window.decorView.systemUiVisibility = flags

        val maxWidth = dp(560)
        sheet = object : LinearLayout(this) {
            override fun onMeasure(w: Int, h: Int) {
                val width = MeasureSpec.getSize(w).coerceAtMost(maxWidth)
                super.onMeasure(MeasureSpec.makeMeasureSpec(width, MeasureSpec.EXACTLY), h)
            }
        }.apply {
            orientation = LinearLayout.VERTICAL
            isClickable = true
            background = GradientDrawable().apply {
                setColor(p.surface)
                cornerRadii = FloatArray(8) { i -> if (i < 4) dp(28).toFloat() else 0f }
            }
            addView(View(context).apply {
                background = pill(p.outline)
            }, LinearLayout.LayoutParams(dp(32), dp(4)).apply {
                gravity = Gravity.CENTER_HORIZONTAL
                bottomMargin = dp(18)
            })
        }
        scrim = FrameLayout(this).apply {
            background = ColorDrawable(p.scrim)
            setOnClickListener { if (dismissible) close() }
            addView(sheet, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL))
            setOnApplyWindowInsetsListener { _, insets ->
                val bottom = if (Build.VERSION.SDK_INT >= 30) insets.getInsets(WindowInsets.Type.systemBars()).bottom else insets.systemWindowInsetBottom
                sheet.setPadding(dp(24), dp(10), dp(24), dp(16) + bottom)
                insets
            }
        }
        setContentView(scrim)
    }

    private fun LinearLayout.header(version: String, subtitle: String?) {
        val icon = ImageView(context).apply { setImageDrawable(applicationInfo.loadIcon(packageManager)) }
        val col = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            addView(text(13f, p.accent).apply { typeface = MEDIUM; text = getString(R.string.amarit_update_available) })
            addView(text(20f, p.onSurface).apply {
                typeface = MEDIUM
                text = appLabel()
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            }, lp(top = 2))
            addView(versions(version), lp(top = 6))
        }
        addView(LinearLayout(context).apply {
            gravity = Gravity.CENTER_VERTICAL
            addView(icon, LinearLayout.LayoutParams(dp(60), dp(60)).apply { marginEnd = dp(16) })
            addView(col, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        })
        if (subtitle != null) addView(text(14f, p.muted).apply { text = subtitle }, lp(top = 18))
    }

    // The running version, an arrow, then the new one in a tinted pill.
    private fun versions(version: String) = LinearLayout(this).apply {
        gravity = Gravity.CENTER_VERTICAL
        addView(text(14f, p.muted).apply { text = updater.installed.versionName.removePrefix("v") })
        addView(text(14f, p.muted).apply { text = "→"; setPadding(dp(8), 0, dp(8), 0) })
        addView(text(14f, p.onAccentContainer).apply {
            typeface = MEDIUM
            text = version.removePrefix("v")
            maxLines = 1
            ellipsize = TextUtils.TruncateAt.END
            background = pill(p.accentContainer)
            setPadding(dp(10), dp(2), dp(10), dp(2))
        })
    }

    private fun banner(s: String) = text(14f, p.onWarn).apply {
        text = s
        background = rounded(p.warn, 14)
        setPadding(dp(14), dp(12), dp(14), dp(12))
        layoutParams = lp(top = 16)
    }

    // Notes are a URL by the spec; anything else is shown as written.
    private fun notes(n: String): View {
        if (n.startsWith("https://") || n.startsWith("http://")) {
            return text(15f, p.accent).apply {
                typeface = MEDIUM
                text = getString(R.string.amarit_whats_new) + "  ↗"
                gravity = Gravity.CENTER_VERTICAL
                minHeight = dp(48)
                setPadding(dp(16), 0, dp(16), 0)
                background = RippleDrawable(ColorStateList.valueOf(p.ripple), rounded(p.tonal, 14), null)
                setOnClickListener {
                    try {
                        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(n)))
                    } catch (e: ActivityNotFoundException) {
                        Log.w(Amarit.TAG, "no app opens $n")
                    }
                }
                layoutParams = lp(top = 16)
            }
        }
        val box = ScrollView(this).apply {
            background = rounded(p.tonal, 14)
            isVerticalFadingEdgeEnabled = true
            addView(text(14f, p.onSurface).apply {
                text = n.trim()
                setLineSpacing(0f, 1.3f)
                setPadding(dp(16), dp(14), dp(16), dp(14))
            })
        }
        return object : FrameLayout(this) {
            override fun onMeasure(w: Int, h: Int) =
                super.onMeasure(w, MeasureSpec.makeMeasureSpec(dp(220), MeasureSpec.AT_MOST))
        }.apply {
            addView(box)
            layoutParams = lp(top = 16)
        }
    }

    private fun body(s: String) = text(15f, p.muted).apply {
        text = s
        setLineSpacing(0f, 1.25f)
        layoutParams = lp(top = 12)
    }

    private fun actions(vararg buttons: View) = LinearLayout(this).apply {
        buttons.forEachIndexed { i, b ->
            addView(b, LinearLayout.LayoutParams(0, dp(52), 1f).apply { if (i > 0) marginStart = dp(12) })
        }
        layoutParams = lp(top = 24)
    }

    private fun button(label: Int, filled: Boolean, onClick: () -> Unit) = TextView(this).apply {
        setText(label)
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
        typeface = MEDIUM
        gravity = Gravity.CENTER
        isAllCaps = false
        setTextColor(if (filled) p.onAccent else p.onSurface)
        background = RippleDrawable(ColorStateList.valueOf(p.ripple), pill(if (filled) p.accent else p.tonal), null)
        setOnClickListener { if (!closing) onClick() }
    }

    private fun quiet(label: Int, onClick: () -> Unit) = TextView(this).apply {
        setText(label)
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
        setTextColor(p.muted)
        gravity = Gravity.CENTER
        minHeight = dp(44)
        background = RippleDrawable(ColorStateList.valueOf(p.ripple), null, pill(Color.WHITE))
        setOnClickListener { if (!closing) onClick() }
        setPadding(dp(16), 0, dp(16), 0)
        layoutParams = LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply {
            gravity = Gravity.CENTER_HORIZONTAL
            topMargin = dp(6)
        }
    }

    private fun progressBar() = ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal).apply {
        max = 1000
        progressDrawable = LayerDrawable(arrayOf<Drawable>(pill(p.tonal), ClipDrawable(pill(p.accent), Gravity.START, ClipDrawable.HORIZONTAL))).apply {
            setId(0, android.R.id.background)
            setId(1, android.R.id.progress)
        }
    }

    private fun text(sp: Float, color: Int) = TextView(this).apply {
        setTextSize(TypedValue.COMPLEX_UNIT_SP, sp)
        setTextColor(color)
    }

    private fun lp(height: Int = -1, top: Int = 0, bottom: Int = 0) = LinearLayout.LayoutParams(
        ViewGroup.LayoutParams.MATCH_PARENT, if (height < 0) ViewGroup.LayoutParams.WRAP_CONTENT else dp(height),
    ).apply {
        topMargin = dp(top)
        bottomMargin = dp(bottom)
    }

    private fun pill(color: Int) = rounded(color, 999)

    private fun rounded(color: Int, radiusDp: Int) = GradientDrawable().apply {
        setColor(color)
        cornerRadius = dp(radiusDp).toFloat()
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density + 0.5f).toInt()

    private fun appLabel() = applicationInfo.loadLabel(packageManager).toString()

    private fun toast(s: String) = android.widget.Toast.makeText(this, s, android.widget.Toast.LENGTH_SHORT).show()

    /** The sheet's colours: the system accent on Android 12+, a neutral blue before. */
    private class Palette(
        val dark: Boolean,
        val surface: Int,
        val onSurface: Int,
        val muted: Int,
        val outline: Int,
        val tonal: Int,
        val scrim: Int,
        val ripple: Int,
        val accent: Int,
        val onAccent: Int,
        val accentContainer: Int,
        val onAccentContainer: Int,
        val warn: Int,
        val onWarn: Int,
        val error: Int,
    ) {
        companion object {
            fun of(c: Context): Palette {
                val dark = c.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
                fun sys(id: Int, fallback: Int) = if (Build.VERSION.SDK_INT >= 31) c.getColor(id) else fallback
                return if (dark) Palette(
                    dark = true,
                    surface = 0xFF1E1F23.toInt(), onSurface = 0xFFE6E6EB.toInt(), muted = 0xFFA4A7AE.toInt(),
                    outline = 0xFF45474D.toInt(), tonal = 0xFF2B2D32.toInt(), scrim = 0x99000000.toInt(), ripple = 0x33FFFFFF,
                    accent = sys(android.R.color.system_accent1_200, 0xFFA8C7FA.toInt()),
                    onAccent = sys(android.R.color.system_accent1_800, 0xFF062E6F.toInt()),
                    accentContainer = sys(android.R.color.system_accent1_700, 0xFF0B4A9E.toInt()),
                    onAccentContainer = sys(android.R.color.system_accent1_100, 0xFFD6E3FF.toInt()),
                    warn = 0xFF4A2B12.toInt(), onWarn = 0xFFFFDDB8.toInt(), error = 0xFFF2B8B5.toInt(),
                ) else Palette(
                    dark = false,
                    surface = 0xFFFFFFFF.toInt(), onSurface = 0xFF1B1B1F.toInt(), muted = 0xFF5E6168.toInt(),
                    outline = 0xFFD5D7DC.toInt(), tonal = 0xFFEFF1F5.toInt(), scrim = 0x66000000, ripple = 0x22000000,
                    accent = sys(android.R.color.system_accent1_600, 0xFF1A5FD0.toInt()),
                    onAccent = sys(android.R.color.system_accent1_0, 0xFFFFFFFF.toInt()),
                    accentContainer = sys(android.R.color.system_accent1_100, 0xFFD6E3FF.toInt()),
                    onAccentContainer = sys(android.R.color.system_accent1_800, 0xFF0B3A8A.toInt()),
                    warn = 0xFFFFF1E0.toInt(), onWarn = 0xFF7A4100.toInt(), error = 0xFFB3261E.toInt(),
                )
            }
        }
    }

    companion object {
        const val EXTRA_VERSION = "version"

        private val MEDIUM: Typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)

        fun intent(context: Context, version: String): Intent =
            Intent(context, UpdateActivity::class.java)
                .putExtra(EXTRA_VERSION, version)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)

        /** Shows the prompt for a decision this process already has. */
        fun show(activity: Activity, d: Decision) {
            val v = d.version ?: return
            activity.startActivity(Intent(activity, UpdateActivity::class.java).putExtra(EXTRA_VERSION, v))
        }
    }
}
