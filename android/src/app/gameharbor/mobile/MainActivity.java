package app.gameharbor.mobile;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.graphics.Color;
import android.widget.FrameLayout;
import android.os.Bundle;
import android.os.PersistableBundle;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.*;
import android.widget.Toast;
import org.json.JSONObject;
import java.io.*;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import static java.nio.charset.StandardCharsets.UTF_8;

/** Native capabilities are only attached to the offline app. Guest websites open separately. */
public final class MainActivity extends Activity {
    private static final String ORIGIN = "https://appassets.androidplatform.net/";
    private static final ExecutorService NETWORK = Executors.newSingleThreadExecutor();
    private WebView web;
    private String incoming = "";
    private boolean loaded;
    private byte[] home;

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        home = getNoBackupFilesDir().getAbsolutePath().getBytes(UTF_8);
        getWindow().setBackgroundDrawable(new android.graphics.drawable.ColorDrawable(Color.rgb(15,17,35)));
        web = new WebView(this);
        web.setBackgroundColor(Color.rgb(15,17,35));
        web.setSaveEnabled(false);
        web.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
        FrameLayout frame = new FrameLayout(this);
        frame.addView(web);
        frame.setOnApplyWindowInsetsListener((v, insets) -> {
            if (android.os.Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets i = insets.getInsets(WindowInsets.Type.systemBars()
                    | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                v.setPadding(i.left, i.top, i.right, i.bottom);
            }
            return insets;
        });
        WebSettings settings = web.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setAllowContentAccess(false);
        settings.setAllowFileAccess(false);
        settings.setAllowFileAccessFromFileURLs(false);
        settings.setAllowUniversalAccessFromFileURLs(false);
        settings.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        settings.setCacheMode(WebSettings.LOAD_NO_CACHE);
        settings.setDomStorageEnabled(false);
        settings.setBlockNetworkLoads(true);
        web.setWebChromeClient(new WebChromeClient());
        web.setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView w, WebResourceRequest request) {
                return true;
            }
            @Override public WebResourceResponse shouldInterceptRequest(WebView w, WebResourceRequest request) {
                String url = request.getUrl().toString();
                if (url.startsWith(ORIGIN)) {
                    String name = url.substring(ORIGIN.length());
                    if (name.matches("(?:phone|community|art)\\.js|phone\\.css|index\\.html")) {
                        String type = name.endsWith(".js") ? "application/javascript" :
                            name.endsWith(".css") ? "text/css" : "text/html";
                        try {
                            InputStream source = name.equals("index.html") ? page() : getAssets().open(name);
                            return new WebResourceResponse(type, "UTF-8", source);
                        } catch (IOException ignored) {}
                    }
                }
                return new WebResourceResponse("text/plain", "UTF-8", 403, "Blocked", null,
                        new ByteArrayInputStream(new byte[0]));
            }
            @Override public void onPageFinished(WebView view, String url) {
                if (url.equals(ORIGIN+"index.html")) { loaded=true; deliver(); }
            }
        });
        web.addJavascriptInterface(new Phone(), "Harbor");
        setContentView(frame);
        if (android.os.Build.VERSION.SDK_INT >= 33) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT, this::navigateBack);
        }
        accept(getIntent());
        web.loadUrl(ORIGIN+"index.html");
    }

    private String asset(String name) throws IOException {
        try (InputStream in = getAssets().open(name); ByteArrayOutputStream bytes = new ByteArrayOutputStream()) {
            byte[] block = new byte[8192];
            for (int n; (n=in.read(block))>0;) bytes.write(block,0,n);
            return new String(bytes.toByteArray(), UTF_8);
        }
    }

    private InputStream page() throws IOException {
        String html = asset("index.html").replace("<!--COMMUNITY-->", asset("panel.html"));
        return new ByteArrayInputStream(html.getBytes(UTF_8));
    }

    private void evaluate(String js) {
        if (web != null && !isFinishing()) web.evaluateJavascript(js, null);
    }
    private void accept(Intent intent) {
        if (intent == null || !Intent.ACTION_SEND.equals(intent.getAction()) ||
                !"text/plain".equals(intent.getType())) return;
        String text = intent.getStringExtra(Intent.EXTRA_TEXT);
        setIntent(new Intent());
        if (text == null || text.length() > 16384) { notice("Share a shorter invitation."); return; }
        incoming = Hosts.extract(text);
        if (incoming == null || incoming.isEmpty()) { notice("Share a Game Harbor home invitation from a PC."); return; }
        deliver();
    }
    private void deliver() {
        if (loaded && incoming != null && !incoming.isEmpty()) {
            evaluate("showInvitation("+JSONObject.quote(incoming)+")");
            incoming="";
        }
    }
    private void notice(String text) { Toast.makeText(this,text,Toast.LENGTH_SHORT).show(); }
    @Override protected void onNewIntent(Intent intent) { super.onNewIntent(intent); accept(intent); }
    @Override public void onBackPressed() { navigateBack(); }
    private void navigateBack() {
        web.evaluateJavascript("window.goBack && goBack()", value -> {
            if (!"true".equals(value)) moveTaskToBack(true);
        });
    }
    @Override protected void onResume() {
        super.onResume();
        if (web != null) { web.onResume(); if (loaded) evaluate("refreshHome()"); }
    }
    @Override protected void onPause() {
        if (web != null) {
            evaluate("document.getElementById('socialSecret').replaceChildren()");
            web.onPause();
        }
        super.onPause();
    }
    @Override protected void onStop() {
        NETWORK.execute(Community::closeClient);
        super.onStop();
    }
    @Override protected void onDestroy() {
        loaded=false;
        web.removeJavascriptInterface("Harbor");
        web.destroy();
        web=null;
        super.onDestroy();
    }

    private final class Phone {
        @JavascriptInterface public void request(int id, String body) {
            if (id < 1) return;
            if (body == null || body.length() > 16384) {
                String error = "{\"error\":\"Use a shorter message or code.\"}";
                runOnUiThread(() -> evaluate("reply("+id+","+JSONObject.quote(error)+")"));
                return;
            }
            NETWORK.execute(() -> {
                byte[] result = Community.exchange(home, body.getBytes(UTF_8));
                String json = result == null ? "{\"error\":\"Unable to connect.\"}" : new String(result, UTF_8);
                runOnUiThread(() -> evaluate("reply("+id+","+JSONObject.quote(json)+")"));
            });
        }
        @JavascriptInterface public void copy(String value, boolean sensitive) {
            if (value == null || value.length() > 8192) return;
            runOnUiThread(() -> {
                ClipData clip = ClipData.newPlainText("Game Harbor", value);
                if (sensitive) {
                    PersistableBundle extras = new PersistableBundle();
                    extras.putBoolean("android.content.extra.IS_SENSITIVE",true);
                    clip.getDescription().setExtras(extras);
                }
                getSystemService(ClipboardManager.class).setPrimaryClip(clip);
                if (android.os.Build.VERSION.SDK_INT < 33) notice("Copied");
            });
        }
        @JavascriptInterface public void share(String text) {
            if (text == null || text.length() > 8192) return;
            runOnUiThread(() -> {
                Intent send = new Intent(Intent.ACTION_SEND).setType("text/plain")
                        .putExtra(Intent.EXTRA_TEXT,text);
                startActivity(Intent.createChooser(send, "Share join details"));
            });
        }
        @JavascriptInterface public String hosts() { return Hosts.saved(MainActivity.this); }
        @JavascriptInterface public void clearHosts() { Hosts.clear(MainActivity.this); }
        @JavascriptInterface public void open(String text) {
            runOnUiThread(() -> {
                try {
                    Hosts.open(MainActivity.this,text);
                    evaluate("openedHost()");
                } catch (IllegalArgumentException | IllegalStateException e) { notice(e.getMessage()); }
            });
        }
        @JavascriptInterface public String library() {
            return getSharedPreferences("library", MODE_PRIVATE).getString("servers","[]");
        }
        @JavascriptInterface public boolean save(String text) {
            if (text == null || text.length() > 65536) return false;
            return getSharedPreferences("library", MODE_PRIVATE).edit().putString("servers",text).commit();
        }
    }
}
