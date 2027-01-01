package io.redawn.gate;

import android.net.Uri;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import org.json.JSONObject;
import io.redawn.gate.NetworkCheck.Profile;

// The local settings document is isolated from the remote Gate and cannot load network content.
final class SettingsView extends WebView {
    private final MainActivity app;
    private boolean ready;
    private JSONObject init,last;
    SettingsView(MainActivity owner,String html) {
        super(owner);app=owner;
        setBackgroundColor(0xfff3f6fb);
        WebSettings cfg=getSettings();
        cfg.setAllowFileAccess(false); cfg.setAllowContentAccess(false);
        cfg.setBlockNetworkLoads(true); cfg.setJavaScriptEnabled(true);
        cfg.setCacheMode(WebSettings.LOAD_NO_CACHE);
        setWebViewClient(new WebViewClient(){
            @Override public void onPageFinished(WebView v,String url){ready=true;sync();}
            @Override public boolean shouldOverrideUrlLoading(WebView w,WebResourceRequest req) {
                Uri u=req.getUrl();
                if(req.isForMainFrame() && "rdgate".equals(u.getScheme()) && u.toString().length()<=5000) {
                    String action=u.getHost();
                    if("orient".equals(action)){
                        try{app.orientation(new JSONObject(u.getQueryParameter("data")).getBoolean("landscape"));}catch(Exception ignored){}
                        return true;
                    }
                    if("back".equals(action)){app.returnToGate();return true;}
                    if("forget".equals(action)){app.forget();return true;}
                    if("test".equals(action)||"connect".equals(action)) {
                        try {
                            JSONObject data=new JSONObject(u.getQueryParameter("data"));
                            Profile p=new Profile(data.getString("lan"),data.getString("relay"),data.getString("mode"),data.getBoolean("auto"));
                            app.submit(p,action.equals("connect"));
                        }catch(Exception e){error("请检查地址。局域网可填私网 IPv4 或 .local 名称，远程可填域名、网址或 IP:端口，两者须使用不同主机。");}
                    }
                }
                return true;
            }
        });
        loadDataWithBaseURL("https://settings.invalid/",html,"text/html","UTF-8",null);
    }
    void show(Profile saved,Profile defaults,boolean back,boolean trusted) {
        init=saved.json(); last=null;
        try {init.put("defaults",defaults.json()).put("back",back).put("saved",trusted).put("landscape",app.landscape());}catch(Exception ignored){}
        sync();
    }
    void error(String message){result(NetworkCheck.jsonObject("error",message));}
    void result(JSONObject status){
        last=status;
        if(ready) evaluateJavascript("window.showResult("+status+")",null);
    }
    private void sync(){
        if(ready && init!=null) {
            evaluateJavascript("window.setup("+init+")",null);
            if(last!=null)result(last);
        }
    }
}
