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
import android.text.Spanned
import android.text.TextUtils
import android.transition.AutoTransition
import android.transition.TransitionManager
import android.text.SpannableStringBuilder
import android.text.style.BulletSpan
import android.util.Log
import android.util.TypedValue
import android.view.ContextThemeWrapper
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowManager
import android.view.animation.DecelerateInterpolator
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.PopupMenu
import android.widget.ProgressBar
import android.widget.ScrollView
import android.widget.TextView
import java.io.File

/**
 * The default prompt: a bottom sheet over a translucent activity, started
 * from the notification or from [Updater.promptIfAvailable]. Update or
 * Later, with Skip this version in the menu; then the download with
 * progress, then the installer's own confirmation. Drawn from platform views
 * alone, in the app's [Amarit.accent] and [Amarit.dark], else the system's.
 * An app that wants its own UI uses [Updater] directly and never sees this.
 */
class UpdateActivity : Activity() {
    private lateinit var updater: Updater
    private var decision: Decision? = null
    private var awaitingPermission = false
    private var dismissible = true
    private var closing = false

    // What back and a tap outside do: Later while the update is on offer, else just close.
    private var dismiss: () -> Unit = ::close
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
        p = Palette.of(this, u.config)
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
            if (updater.canInstall()) decision?.let { downloadAndInstall(it) } else dismiss()
        }
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (dismissible) dismiss()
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
        dismiss = { updater.later(version); close() }
        show {
            header(version, getString(R.string.amarit_size, "%.1f".format(asset.size / 1048576.0)), if (d.mandatory) null else more(version))
            if (d.belowFloor) addView(warning(getString(R.string.amarit_unsupported)))
            else if (d.release?.critical == true) addView(warning(getString(R.string.amarit_critical)))
            d.notes?.let { addView(notes(it)) }
            addView(actions(button(R.string.amarit_later, false) { dismiss() }, button(R.string.amarit_install, true) { startInstall(d) }))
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
            header(version, null)
            addView(body(getString(R.string.amarit_allow_text, appLabel())))
            addView(actions(button(R.string.amarit_later, false) { dismiss() }, button(R.string.amarit_continue, true) {
                awaitingPermission = true
                startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:$packageName")))
            }))
        }
    }

    // retry: whether a release gone since the check may be replaced by the one the channel names now.
    private fun downloadAndInstall(d: Decision, retry: Boolean = true) {
        val version = d.version ?: return finish()
        val bar = progressBar()
        val done = text(13f, p.muted)
        val pct = text(13f, p.onSurface).apply { typeface = MEDIUM; gravity = Gravity.END }
        val status = text(14f, p.onSurface).apply { text = getString(R.string.amarit_downloading, version) }
        dismissible = false
        show {
            header(version, null)
            addView(status, lp(top = 20))
            addView(bar, lp(height = 4, top = 12))
            addView(LinearLayout(context).apply {
                addView(done, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
                addView(pct)
            }, lp(top = 10, bottom = 8))
        }
        Thread({
            try {
                val file: File = try {
                    updater.download(d) { got, total ->
                        runOnUiThread {
                            bar.setProgress((got * 1000 / total).toInt(), true)
                            done.text = getString(R.string.amarit_of, "%.1f".format(got / 1048576.0), "%.1f".format(total / 1048576.0))
                            pct.text = "${got * 100 / total}%"
                        }
                    }
                } catch (e: Updater.Gone) {
                    // A newer publish pruned it after the check: follow the channel once.
                    val now = if (retry) updater.check() else null
                    if (now == null || !now.update || now.version == version) throw e
                    Log.i(Amarit.TAG, "$version is gone; the channel now names ${now.version}")
                    runOnUiThread { if (!isFinishing) downloadAndInstall(now, retry = false) }
                    return@Thread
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
        dismiss = ::close
        show {
            addView(text(18f, p.error).apply { typeface = MEDIUM; text = getString(R.string.amarit_failed) })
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
        sheet.removeAllViews()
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
                cornerRadii = FloatArray(8) { i -> if (i < 4) dp(24).toFloat() else 0f }
            }
        }
        scrim = FrameLayout(this).apply {
            background = ColorDrawable(p.scrim)
            setOnClickListener { if (dismissible) dismiss() }
            addView(sheet, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM or Gravity.CENTER_HORIZONTAL))
            setOnApplyWindowInsetsListener { _, insets ->
                val bottom = if (Build.VERSION.SDK_INT >= 30) insets.getInsets(WindowInsets.Type.systemBars()).bottom else insets.systemWindowInsetBottom
                sheet.setPadding(dp(24), dp(24), dp(24), dp(12) + bottom)
                insets
            }
        }
        setContentView(scrim)
    }

    // Icon, name, and "1.4.2 → 1.5.0 · 0.6 MB" on one quiet line.
    private fun LinearLayout.header(version: String, size: String?, end: View? = null) {
        val line = StringBuilder(updater.installed.versionName.removePrefix("v")).append("  →  ").append(version.removePrefix("v"))
        if (size != null) line.append("  ·  ").append(size)
        val col = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            addView(text(18f, p.onSurface).apply {
                typeface = MEDIUM
                text = appLabel()
                maxLines = 1
                ellipsize = TextUtils.TruncateAt.END
            })
            addView(text(14f, p.muted).apply { text = line; maxLines = 1; ellipsize = TextUtils.TruncateAt.END }, lp(top = 2))
        }
        addView(LinearLayout(context).apply {
            gravity = Gravity.CENTER_VERTICAL
            addView(ImageView(context).apply { setImageDrawable(applicationInfo.loadIcon(packageManager)) },
                LinearLayout.LayoutParams(dp(44), dp(44)).apply { marginEnd = dp(14) })
            addView(col, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            if (end != null) addView(end, LinearLayout.LayoutParams(dp(44), dp(44)).apply { marginEnd = -dp(12) })
        })
    }

    // Skip is for good, so it takes two taps.
    private fun more(version: String) = text(20f, p.muted).apply {
        text = "⋮"
        contentDescription = getString(R.string.amarit_more)
        gravity = Gravity.CENTER
        background = RippleDrawable(ColorStateList.valueOf(p.ripple), null, pill(Color.WHITE))
        setOnClickListener {
            val look = if (p.dark) android.R.style.Theme_DeviceDefault else android.R.style.Theme_DeviceDefault_Light
            PopupMenu(ContextThemeWrapper(context, look), this, Gravity.END).apply {
                menu.add(R.string.amarit_skip)
                setOnMenuItemClickListener {
                    updater.skip(version)
                    close()
                    true
                }
            }.show()
        }
    }

    private fun warning(s: String) = text(14f, p.warn).apply {
        text = s
        layoutParams = lp(top = 16)
    }

    // A URL is a link; anything else is shown as written, a line that starts "- " or "* " as a bullet.
    private fun notes(n: String): View {
        if (n.startsWith("https://") || n.startsWith("http://")) {
            return text(14f, p.accent).apply {
                typeface = MEDIUM
                text = getString(R.string.amarit_whats_new) + " ↗"
                gravity = Gravity.CENTER_VERTICAL
                minHeight = dp(40)
                background = RippleDrawable(ColorStateList.valueOf(p.ripple), null, rounded(Color.WHITE, 8))
                setOnClickListener {
                    try {
                        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(n)))
                    } catch (e: ActivityNotFoundException) {
                        Log.w(Amarit.TAG, "no app opens $n")
                    }
                }
                layoutParams = LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = dp(8) }
            }
        }
        val box = ScrollView(this).apply {
            isVerticalFadingEdgeEnabled = true
            addView(text(14f, p.onSurface).apply {
                text = bullets(n.trim())
                setLineSpacing(0f, 1.3f)
            })
        }
        return object : FrameLayout(this) {
            override fun onMeasure(w: Int, h: Int) =
                super.onMeasure(w, MeasureSpec.makeMeasureSpec(dp(200), MeasureSpec.AT_MOST))
        }.apply {
            addView(box)
            layoutParams = lp(top = 16)
        }
    }

    private fun bullets(n: String) = SpannableStringBuilder().apply {
        for (line in n.lines()) {
            if (isNotEmpty()) append('\n')
            if (line.startsWith("- ") || line.startsWith("* ")) {
                append(line.drop(2), BulletSpan(dp(10), p.accent), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
            } else {
                append(line)
            }
        }
    }

    private fun body(s: String) = text(14f, p.muted).apply {
        text = s
        setLineSpacing(0f, 1.25f)
        layoutParams = lp(top = 12)
    }

    private fun actions(vararg buttons: View) = LinearLayout(this).apply {
        gravity = Gravity.CENTER_VERTICAL or Gravity.END
        for (b in buttons) addView(b, LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, dp(44)).apply { marginStart = dp(8) })
        layoutParams = lp(top = 20)
    }

    private fun button(label: Int, filled: Boolean, onClick: () -> Unit) = TextView(this).apply {
        setText(label)
        setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
        typeface = MEDIUM
        gravity = Gravity.CENTER
        isAllCaps = false
        setPadding(dp(if (filled) 22 else 14), 0, dp(if (filled) 22 else 14), 0)
        setTextColor(if (filled) p.onAccent else p.muted)
        background = if (filled) RippleDrawable(ColorStateList.valueOf(p.ripple), pill(p.accent), null)
        else RippleDrawable(ColorStateList.valueOf(p.ripple), null, pill(Color.WHITE))
        setOnClickListener { if (!closing) onClick() }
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

    /** The sheet's colours. The accent is the app's, else the system's on Android 12+, else a neutral blue. */
    private class Palette(
        val dark: Boolean,
        val surface: Int,
        val onSurface: Int,
        val muted: Int,
        val tonal: Int,
        val scrim: Int,
        val ripple: Int,
        val accent: Int,
        val onAccent: Int,
        val warn: Int,
        val error: Int,
    ) {
        companion object {
            fun of(c: Context, cfg: Amarit.Config): Palette {
                val dark = cfg.dark ?: (c.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES)
                // Black text on a light accent, white on a dark one; 0.18 is where their contrast is equal.
                val onAccent = cfg.accent?.let { if (Color.luminance(it) > 0.18f) Color.BLACK else Color.WHITE }
                fun sys(id: Int, fallback: Int) = if (Build.VERSION.SDK_INT >= 31) c.getColor(id) else fallback
                return if (dark) Palette(
                    dark = true,
                    surface = 0xFF1E1F23.toInt(), onSurface = 0xFFE6E6EB.toInt(), muted = 0xFFA4A7AE.toInt(),
                    tonal = 0xFF2B2D32.toInt(), scrim = 0x99000000.toInt(), ripple = 0x33FFFFFF,
                    accent = cfg.accent ?: sys(android.R.color.system_accent1_200, 0xFFA8C7FA.toInt()),
                    onAccent = onAccent ?: sys(android.R.color.system_accent1_800, 0xFF062E6F.toInt()),
                    warn = 0xFFFFB870.toInt(), error = 0xFFF2B8B5.toInt(),
                ) else Palette(
                    dark = false,
                    surface = 0xFFFFFFFF.toInt(), onSurface = 0xFF1B1B1F.toInt(), muted = 0xFF5E6168.toInt(),
                    tonal = 0xFFEFF1F5.toInt(), scrim = 0x66000000, ripple = 0x22000000,
                    accent = cfg.accent ?: sys(android.R.color.system_accent1_600, 0xFF1A5FD0.toInt()),
                    onAccent = onAccent ?: sys(android.R.color.system_accent1_0, 0xFFFFFFFF.toInt()),
                    warn = 0xFF9A5200.toInt(), error = 0xFFB3261E.toInt(),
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
