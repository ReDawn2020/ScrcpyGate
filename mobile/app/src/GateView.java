package io.redawn.gate;

import android.annotation.SuppressLint;
import android.graphics.Bitmap;
import android.net.Uri;
import android.net.http.SslError;
import android.os.SystemClock;
import android.view.View;
import android.webkit.CookieManager;
import android.webkit.SslErrorHandler;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import org.json.JSONObject;

final class GateView extends WebView {
    private final MainActivity app;
    private final String actions, media, compat;
    private final LocalUI local;
    private volatile String origin="";
    private volatile boolean forceRelay;
    private String requested="", playback="";
    private boolean clearHistory, failed, committed;
    private long nextDiscovery;
    private boolean firstRead=true;
    private int document, task;

    @SuppressLint("SetJavaScriptEnabled")
    GateView(MainActivity owner) {
        super(owner); app=owner;
        local=new LocalUI(owner.getAssets());
        actions=app.asset("shortcuts.js");
        media=app.asset("media.js");
        compat="window.__rdOrientation="+app.landscape()+";"+app.asset("compat.js");
        setBackgroundColor(0xfff5f7fb);
        setOverScrollMode(View.OVER_SCROLL_NEVER);
        WebSettings s=getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setAllowFileAccess(false);s.setAllowContentAccess(false);
        s.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        s.setJavaScriptCanOpenWindowsAutomatically(false);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setUseWideViewPort(true);
        s.setSupportMultipleWindows(false);
        CookieManager.getInstance().setAcceptThirdPartyCookies(this,false);
        setWebChromeClient(new WebChromeClient(){
            @Override public void onShowCustomView(View v,CustomViewCallback cb){app.showVideo(v,cb);}
            @Override public void onHideCustomView(){app.hideVideo();}
        });
        setWebViewClient(new WebViewClient(){
            @Override public WebResourceResponse shouldInterceptRequest(WebView v,WebResourceRequest req) {
                return local.open(origin,req,forceRelay,app.landscape());
            }
            @Override public boolean shouldOverrideUrlLoading(WebView w,WebResourceRequest r) {
                if(!r.isForMainFrame()) return false;
                if(Routes.same(origin,r.getUrl().toString())) return false;
                app.message("已阻止离开当前 Gate 的跳转");
                return true;
            }
            @Override public void onPageStarted(WebView w,String url,Bitmap icon) {
                document++; committed=false; app.admin(false);
                if(!Routes.same(origin,url)) {stopLoading();return;}
                failed=false; nextDiscovery=0; firstRead=true;
                app.loading(true);
            }
            @Override public void onPageCommitVisible(WebView v,String url) {
                if(Routes.same(origin,url))evaluateJavascript(compat,null);
            }
            @Override public void onPageFinished(WebView v,String url) {
                if(!Routes.same(origin,url) || failed || !Routes.same(origin,getUrl()))return;
                if(clearHistory){clearHistory();clearHistory=false;}
                committed=true; app.loading(false);
                evaluateJavascript(compat,null);
                CookieManager.getInstance().flush();
                nextDiscovery=0;
                readState();
                if(workbench() && !requested.isEmpty())runAction(++task,0);
            }
            @Override public void onReceivedSslError(WebView v,SslErrorHandler h,SslError e){
                h.cancel();
                if(Routes.same(origin,e.getUrl())) problem("证书校验失败，请检查 Gate 的 HTTPS 配置");
            }
            @Override public void onReceivedError(WebView v,WebResourceRequest r,WebResourceError e){
                if(r.isForMainFrame() && Routes.same(origin,r.getUrl().toString())) problem("此入口加载失败，正在重新检查连接");
            }
            @Override public void onReceivedHttpError(WebView v,WebResourceRequest r,WebResourceResponse e){
                if(r.isForMainFrame() && Routes.same(origin,r.getUrl().toString())) problem("Gate 返回 HTTP "+e.getStatusCode()+"，请检查访问权限");
            }
        });
    }
    private void problem(String detail){
        failed=true;committed=false;
        app.loading(false);app.problem(detail);
    }
    String address(){return origin;}
    boolean broken(){return failed;}
    boolean ready(){return committed && !failed && Routes.same(origin,getUrl());}
    boolean workbench(){
        if(!ready())return false;
        String p=Uri.parse(getUrl()).getPath();
        return "/mirror".equals(p)||"/".equals(p)||"/gate/".equals(p);
    }
    void connect(String target, boolean onlyRelay, boolean refresh) {
        if(origin.equals(target) && forceRelay==onlyRelay && !failed && !refresh) return;
        task++;document++; committed=false;
        forceRelay=onlyRelay;
        failed=false;stopLoading();
        origin=target;
        clearHistory=true;
        String page=target+"/mirror";
        if(!playback.isEmpty()) page+="?device="+Uri.encode(playback);
        playback="";
        loadUrl(page);
    }
    void networkChanged(){nextDiscovery=0;}
    // All callbacks belong to one document. Neither cookies nor passwords cross this interface.
    void readState(){
        if(!ready())return;
        long now=SystemClock.elapsedRealtime();
        boolean discover=workbench() && now>=nextDiscovery && app.canLearn();
        if(discover){nextDiscovery=now+(firstRead?4000:60000);firstRead=false;}
        int stamp=document;
        evaluateJavascript(media+"("+forceRelay+","+discover+")",raw->{
            if(stamp!=document || !ready())return;
            try{
                JSONObject v=new JSONObject(raw);
                if(workbench() && v.optString("device").matches("[a-zA-Z0-9_.:-]{1,128}")) playback=v.optString("device");
                else if(workbench() && v.optString("media").isEmpty())playback="";
                app.admin(v.optBoolean("admin"));
                app.observe(v.optString("media"),v.optBoolean("busy"),v.optString("hint"));
            }catch(Exception ignored){}
        });
    }
    void shortcut(String action) {
        if(failed || origin.isEmpty())return;
        if ("admin".equals(action)) {
            requested="";
            if(ready() && app.isAdmin())loadUrl(origin+"/admin");
            return;
        }
        requested=action;
        if(workbench())runAction(++task,0);
        else if(ready() && "/login".equals(Uri.parse(getUrl()).getPath()))app.message("登录后将打开"+("alas".equals(action)?" ALAS 实例":"设备列表"));
        else if(ready())loadUrl(origin+"/mirror");
    }
    private void runAction(int id,int attempt) {
        if(id!=task||!workbench()||requested.isEmpty())return;
        evaluateJavascript(actions+"("+JSONObject.quote(requested)+")",s->{
            if(id!=task || !workbench())return;
            if("\"ok\"".equals(s)){requested="";return;}
            if(attempt<12){postDelayed(()->runAction(id,attempt+1),260);return;}
            requested="";
            app.message("\"hidden\"".equals(s)?"当前账号未显示 ALAS，请检查 Gate 授权或配置":"工作台还没加载完成，请重试");
        });
    }
    void hidden(){
        if(ready())evaluateJavascript("document.dispatchEvent(new Event('redawn:hide'))",null);
    }
    void back(){
        if(!ready()){app.showHome();return;}
        int stamp=document;
        evaluateJavascript(actions+"('back')",s->{
            if(stamp!=document||"\"closed\"".equals(s))return;
            if(!workbench() && !"/login".equals(Uri.parse(getUrl()).getPath()) && canGoBack())goBack();
            else app.showHome();
        });
    }
    void close(){
        document++;task++;stopLoading();destroy();
    }
}
