package io.redawn.gate;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.pm.ActivityInfo;
import android.content.SharedPreferences;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.Gravity;
import android.view.View;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.view.inputmethod.InputMethodManager;
import android.webkit.CookieManager;
import android.webkit.WebChromeClient;
import android.widget.*;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

import io.redawn.gate.NetworkCheck.Profile;
import io.redawn.gate.NetworkCheck.Result;
import static android.view.ViewGroup.LayoutParams.MATCH_PARENT;
import static android.view.ViewGroup.LayoutParams.WRAP_CONTENT;
import static android.view.View.GONE;
import static android.view.View.VISIBLE;

public final class MainActivity extends Activity {
    private final Handler ui=new Handler(Looper.getMainLooper());
    private final ExecutorService worker=Executors.newFixedThreadPool(3);
    private final Routes.Selector selector=new Routes.Selector();
    private final Profile defaults=new Profile(Preset.LAN,Preset.RELAY,"auto",true);
    private Profile saved;
    private SharedPreferences prefs;
    private ConnectivityManager manager;
    private FrameLayout root;
    private LinearLayout stack,bar,stage;
    private ProgressBar progress;
    private GateView gate;
    private SettingsView settings;
    private TextView route,notice;
    private View adminButton;
    private boolean administrator;
    private View fullVideo;
    private WebChromeClient.CustomViewCallback videoExit;
    private String hint="",active="",media="",pendingAddress="",pendingLane="";
    private int epoch;
    private boolean home,foreground,wide,busy,trusted,registered,immersive,dead;
    private final Runnable health=()->check(saved,false,false);
    private final Runnable stats=new Runnable(){
        @Override public void run(){
            if(!foreground||home||dead)return;
            gate.readState();
            ui.postDelayed(this,2200);
        }
    };
    private final ConnectivityManager.NetworkCallback changes=new ConnectivityManager.NetworkCallback(){
        @Override public void onAvailable(Network n){changed();}
        @Override public void onLost(Network n){changed();}
        @Override public void onLinkPropertiesChanged(Network n,LinkProperties l){changed();}
        private void changed(){
            ui.post(()->{
                if(!dead && !home && foreground){
                    gate.networkChanged();
                    epoch++;
                    schedule(520);
                }
            });
        }
    };

    String asset(String name){
        try(InputStream in=getAssets().open(name);ByteArrayOutputStream out=new ByteArrayOutputStream()){
            byte[] chunk=new byte[4096];int n;
            while((n=in.read(chunk))>0)out.write(chunk,0,n);
            return new String(out.toByteArray(),StandardCharsets.UTF_8);
        }catch(Exception e){throw new IllegalStateException(name,e);}
    }
    private int dp(int value){return Math.round(value*getResources().getDisplayMetrics().density);}
    private boolean dark(){return (getResources().getConfiguration().uiMode&Configuration.UI_MODE_NIGHT_MASK)==Configuration.UI_MODE_NIGHT_YES;}
    @Override public void onCreate(Bundle b){
        super.onCreate(b);
        prefs=getSharedPreferences("client",MODE_PRIVATE);
        applyOrientation();
        trusted=prefs.getBoolean("confirmed",false);
        try{
            saved=new Profile(prefs.getString("lan",defaults.lan),prefs.getString("relay",defaults.relay),
                prefs.getString("mode","auto"),prefs.getBoolean("auto",true));
        }catch(IllegalArgumentException invalid){saved=defaults;trusted=false;}
        manager=(ConnectivityManager)getSystemService(Context.CONNECTIVITY_SERVICE);
        if(android.os.Build.VERSION.SDK_INT>=30)getWindow().setDecorFitsSystemWindows(false);
        root=new FrameLayout(this);
        setContentView(root);
        root.setOnApplyWindowInsetsListener((v,i)->{
            if(android.os.Build.VERSION.SDK_INT>=30){
                android.graphics.Insets area=i.getInsets(WindowInsets.Type.systemBars()|WindowInsets.Type.displayCutout()|WindowInsets.Type.ime());
                root.setPadding(area.left,area.top,area.right,area.bottom);
                return WindowInsets.CONSUMED;
            }
            return i;
        });
        stack=new LinearLayout(this);stack.setOrientation(LinearLayout.VERTICAL);
        root.addView(stack,MATCH_PARENT,MATCH_PARENT);
        notice=new TextView(this);notice.setTextColor(0xff854919);notice.setBackgroundColor(0xffffefd4);
        notice.setGravity(Gravity.CENTER);notice.setTextSize(13);notice.setPadding(dp(9),dp(7),dp(9),dp(7));
        notice.setVisibility(GONE);
        notice.setOnClickListener(v->{
            if(pendingAddress.isEmpty())showHome();
            else switchTo(pendingLane,pendingAddress,false);
        });
        stack.addView(notice,MATCH_PARENT,WRAP_CONTENT);
        gate=new GateView(this);
        stage=new LinearLayout(this);
        stack.addView(stage,new LinearLayout.LayoutParams(MATCH_PARENT,0,1));
        stage.addView(gate);
        bar=new LinearLayout(this);
        stage.addView(bar);
        progress=new ProgressBar(this,null,android.R.attr.progressBarStyleHorizontal);
        progress.setIndeterminate(true);progress.setVisibility(GONE);
        root.addView(progress,new FrameLayout.LayoutParams(MATCH_PARENT,dp(3),Gravity.TOP));
        settings=new SettingsView(this,asset("home.html"));
        root.addView(settings,MATCH_PARENT,MATCH_PARENT);
        restyle();
        showHome();
        if(trusted&&saved.auto)check(saved,true,false);
        else check(saved,false,true);
    }

    boolean landscape(){return prefs.getBoolean("landscape",true);}
    void orientation(boolean value){
        prefs.edit().putBoolean("landscape",value).apply();
        applyOrientation();
    }
    private void applyOrientation(){
        setRequestedOrientation(landscape()?ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE:ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED);
    }
    private void restyle(){
        wide=getResources().getConfiguration().orientation==Configuration.ORIENTATION_LANDSCAPE;
        int paper=dark()?0xff101620:0xfff3f6fb;
        root.setBackgroundColor(paper);settings.setBackgroundColor(paper);
        bar.setBackgroundColor(dark()?0xff1c2534:Color.WHITE);bar.removeAllViews();
        stage.setOrientation(wide?LinearLayout.HORIZONTAL:LinearLayout.VERTICAL);
        bar.setOrientation(wide?LinearLayout.VERTICAL:LinearLayout.HORIZONTAL);
        gate.setLayoutParams(new LinearLayout.LayoutParams(wide?0:MATCH_PARENT,wide?MATCH_PARENT:0,1));
        bar.setLayoutParams(new LinearLayout.LayoutParams(wide?dp(62):MATCH_PARENT,wide?MATCH_PARENT:dp(56)));
        tab("设备",R.drawable.devices,1,v->gate.shortcut("devices"));
        tab("ALAS",R.drawable.alas,1,v->gate.shortcut("alas"));
        tab("后台",R.drawable.admin,1,v->gate.shortcut("admin"));
        adminButton=bar.getChildAt(bar.getChildCount()-1);
        admin(administrator);
        route=tab("线路",R.drawable.routes,wide?1.25f:1.77f,v->showHome());
        route.setContentDescription("线路与连接设置");
        tab("全屏",R.drawable.expand,1,v->setAppFullscreen(true));
        updateLabel();
        if(android.os.Build.VERSION.SDK_INT>=30) {
            WindowInsetsController ic=getWindow().getInsetsController();
            if(ic!=null){
                int light=WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS|WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
                ic.setSystemBarsAppearance(dark()?0:light,light);
            }
        }
    }
    private TextView tab(String label,int icon,float weight,View.OnClickListener click){
        TextView t=new TextView(this); t.setGravity(Gravity.CENTER);t.setText(label);
        t.setTypeface(Typeface.create("sans-serif-medium",Typeface.NORMAL));t.setTextSize(wide?13:12);
        int color=dark()?0xffbbcef1:0xff354765;
        t.setTextColor(color);t.setSingleLine(true);
        t.setOnClickListener(click);
        android.util.TypedValue bg=new android.util.TypedValue();
        getTheme().resolveAttribute(android.R.attr.selectableItemBackground,bg,true);
        t.setBackgroundResource(bg.resourceId);
        Drawable d=getDrawable(icon).mutate(); d.setTint(color);
        t.setCompoundDrawablePadding(dp(3));
        t.setCompoundDrawablesWithIntrinsicBounds(null,d,null,null);
        if(wide){
            t.setSingleLine(false);
            t.setMaxLines(2);
            t.setTextSize(12);
            LinearLayout group=new LinearLayout(this);
            group.setGravity(Gravity.CENTER);
            group.setOnClickListener(click);
            group.addView(t,MATCH_PARENT,WRAP_CONTENT);
            bar.addView(group,new LinearLayout.LayoutParams(MATCH_PARENT,0,weight));
        }else bar.addView(t,new LinearLayout.LayoutParams(0,MATCH_PARENT,weight));
        return t;
    }
    @Override public void onConfigurationChanged(Configuration c){super.onConfigurationChanged(c);restyle();}
    private void updateLabel(){
        String first=active.equals("lan")?"内网":active.equals("relay")?"远程":"检测中";
        String second=media.equals("ws")?"WS 视频":media.equals("p2p")?"P2P 视频":
            media.equals("turn")?"中继视频":media.equals("rtc")?"WebRTC":"线路设置";
        route.setText(first+(wide?"\n":" · ")+second);
        route.setContentDescription(first+"，"+second+"，点击设置线路");
        boolean watching=!home&&!media.isEmpty();
        if(watching)getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        else getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
    }

    boolean isAdmin(){return administrator;}
    void admin(boolean enabled){
        administrator=enabled;
        if(adminButton!=null)adminButton.setVisibility(enabled?VISIBLE:GONE);
    }
    void message(String s){Toast.makeText(this,s,Toast.LENGTH_SHORT).show();}
    void loading(boolean on){progress.setVisibility(on?VISIBLE:GONE);}
    void problem(String s){
        if(home)return;
        if(gate.broken()){
            showHome();
            settings.error(s);
        }else{notice.setText(s);notice.setVisibility(VISIBLE);}
    }
    private void dismissKeys(){
        View v=getCurrentFocus();
        if(v!=null)((InputMethodManager)getSystemService(INPUT_METHOD_SERVICE)).hideSoftInputFromWindow(v.getWindowToken(),0);
    }
    void showHome(){
        if(!home)gate.hidden();
        epoch++; home=true;
        ui.removeCallbacks(health);ui.removeCallbacks(stats);
        dismissKeys();hideVideo();setAppFullscreen(false);
        settings.show(saved,defaults,!gate.address().isEmpty()&&!gate.broken(),trusted);
        settings.setVisibility(VISIBLE);stack.setVisibility(GONE);
        updateLabel();
        if(foreground)check(saved,false,true);
    }
    void returnToGate(){
        if(gate.address().isEmpty()||gate.broken())return;
        epoch++;home=false;dismissKeys();
        settings.setVisibility(GONE);stack.setVisibility(VISIBLE);
        ui.removeCallbacks(stats);ui.post(stats);schedule(600);
        updateLabel();
    }
    void forget(){
        new AlertDialog.Builder(this).setTitle("清除本机登录状态？")
            .setMessage("将关闭当前工作台，并清除这个客户端保存的所有 Gate 登录 Cookie。服务器上的任务会继续运行。")
            .setNegativeButton("取消",null).setPositiveButton("清除",(d,i)->{
                prefs.edit().putBoolean("confirmed",false).apply();
                trusted=false;epoch++;
                admin(false);
                stage.removeView(gate);gate.close();
                gate=new GateView(this);stage.addView(gate,0);restyle();
                CookieManager.getInstance().removeAllCookies(ok->{ CookieManager.getInstance().flush();message("已清除本机登录状态");});
                selector.reset();active="";media="";hint="";busy=false;pendingAddress="";
                showHome();
            }).show();
    }
    void submit(Profile p,boolean connect){
        dismissKeys();
        if(!connect){check(p,false,true);return;}
        if(p.http()&&(!trusted||!saved.same(p))){
            new AlertDialog.Builder(this).setTitle("确认使用 HTTP 入口")
                .setMessage("HTTP 不加密登录信息、会话和画面。请确认这是你的 Gate，并只在可信网络使用。可随时修改为 HTTPS 地址。")
                .setNegativeButton("返回设置",null).setPositiveButton("继续连接",(d,i)->accept(p)).show();
        }else accept(p);
    }
    private void accept(Profile p){
        if(!p.same(saved)){hint="";selector.reset();}
        saved=p; trusted=true; save();
        check(saved,true,false);
    }
    private void save(){
        prefs.edit().putBoolean("confirmed",trusted).putString("lan",saved.lan).putString("relay",saved.relay)
            .putString("mode",saved.mode).putBoolean("auto",saved.auto).apply();
    }

    private void schedule(long delay){
        ui.removeCallbacks(health);
        if(foreground&&!home&&!dead)ui.postDelayed(health,delay);
    }
    private void check(Profile profile,boolean open,boolean test){
        if(dead)return;
        final int id=++epoch;
        final String ip=profile.same(saved)?hint:"";
        if(home)settings.result(NetworkCheck.jsonObject("pending",true,"lan","pending","relay","pending"));
        worker.execute(()->{
            Result result;
            try{result=new NetworkCheck(manager).run(profile,ip,test);}
            catch(RuntimeException error){result=new Result();}
            Result r=result;
            ui.post(()->{
                if(dead||id!=epoch)return;
                if(home)settings.result(r.json());
                if(test)return;
                if(open){

                    if(r.best().isEmpty()){
                        settings.error("暂时无法连接。请检查 Wi-Fi、远程入口地址，再点检测。");
                        return;
                    }
                    selector.reset();
                }
                decide(r,open);
            });
        });
    }
    private void decide(Result r,boolean explicit){
        String lane=selector.sample(r.hasLan(),r.hasRelay());
        if(!lane.equals(r.best())){schedule(1050);return;}
        if(lane.isEmpty()){
            pendingAddress="";
            notice.setText("网络暂不可用，正在重试 · 点此检查线路");
            notice.setVisibility(VISIBLE);schedule(5500);return;
        }
        String address=lane.equals("lan")?r.local:saved.relay;
        boolean changed=!gate.address().equals(address);
        if(!explicit && changed && busy){
            pendingAddress=address;pendingLane=lane;
            notice.setText("可切换到"+(lane.equals("lan")?"局域网":"远程入口")+"，保存编辑后点此切换");
            notice.setVisibility(VISIBLE);schedule(12000);return;
        }
        pendingAddress="";notice.setVisibility(GONE);
        if(changed||explicit||gate.broken())switchTo(lane,address,explicit);
        schedule(25000);
    }
    private void switchTo(String lane,String address,boolean explicit){
        pendingAddress="";notice.setVisibility(GONE);
        if(lane.equals("lan") && !address.equals(saved.lan)){
            saved=new Profile(address,saved.relay,saved.mode,saved.auto); save();
        }
        boolean changed=!address.equals(gate.address());
        if(changed && !active.isEmpty() && !explicit)message(lane.equals("lan")?"已切换到局域网":"已切换到远程入口");
        active=lane; if(changed){media="";busy=false;}
        if(home){dismissKeys();home=false;stack.setVisibility(VISIBLE);settings.setVisibility(GONE);}
        hideVideo();
        updateLabel();
        gate.connect(address,saved.mode.equals("relay"),false);
        ui.removeCallbacks(stats);ui.postDelayed(stats,1300);schedule(25000);
    }
    boolean canLearn(){return !home && saved.mode.equals("auto");}
    void observe(String current,boolean editing,String ip){
        if(home||dead)return;
        media=current;busy=editing;updateLabel();
        if(!busy && !pendingAddress.isEmpty()){pendingAddress="";schedule(0);}
        if(canLearn() && !ip.equals(hint) && !Routes.candidate(saved.lan,ip).isEmpty()){
            hint=ip; schedule(200);
        }
    }

    private void setAppFullscreen(boolean value){
        immersive=value;bar.setVisibility(value?GONE:VISIBLE);
        if(android.os.Build.VERSION.SDK_INT>=30){
            WindowInsetsController ic=getWindow().getInsetsController();
            if(ic!=null){
                ic.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
                if(value)ic.hide(WindowInsets.Type.systemBars());else ic.show(WindowInsets.Type.systemBars());
            }
        }else getWindow().getDecorView().setSystemUiVisibility(value?5894:8208);
    }
    void showVideo(View view,WebChromeClient.CustomViewCallback cb){
        if(fullVideo!=null){cb.onCustomViewHidden();return;}
        fullVideo=view;videoExit=cb;root.addView(view,MATCH_PARENT,MATCH_PARENT);setAppFullscreen(true);
    }
    void hideVideo(){
        if(fullVideo==null)return;
        root.removeView(fullVideo);fullVideo=null;
        WebChromeClient.CustomViewCallback cb=videoExit;videoExit=null;
        setAppFullscreen(false);if(cb!=null)cb.onCustomViewHidden();
    }
    @Override public void onBackPressed(){
        if(fullVideo!=null){hideVideo();return;}
        if(immersive){setAppFullscreen(false);return;}
        if(home){
            if(!gate.address().isEmpty()&&!gate.broken())returnToGate();
            else finish();
        }else gate.back();
    }
    @Override protected void onResume(){
        super.onResume();foreground=true;settings.onResume();gate.onResume();
        try{manager.registerDefaultNetworkCallback(changes);registered=true;}catch(RuntimeException ignored){}
        if(!home){gate.networkChanged();schedule(450);ui.removeCallbacks(stats);ui.post(stats);}
    }
    @Override protected void onPause(){
        foreground=false;
        if(!home)gate.hidden();
        ui.removeCallbacks(health);ui.removeCallbacks(stats);
        if(!home)epoch++;
        if(registered){manager.unregisterNetworkCallback(changes);registered=false;}
        settings.onPause();gate.onPause();CookieManager.getInstance().flush();
        super.onPause();
    }
    @Override protected void onDestroy(){
        dead=true;epoch++;ui.removeCallbacksAndMessages(null);worker.shutdownNow();
        hideVideo();root.removeView(settings);settings.destroy();
        stage.removeView(gate);gate.close();
        super.onDestroy();
    }
}
