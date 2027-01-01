package io.redawn.gate;

import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.SystemClock;
import java.net.Inet4Address;
import java.net.URI;
import java.util.LinkedHashSet;
import org.json.JSONObject;

final class NetworkCheck {
    static final class Profile {
        final String lan, relay, mode;
        final boolean auto;
        Profile(String l, String r, String m, boolean a) {
            lan=Routes.origin(l,true);
            relay=Routes.origin(r,false);
            mode=m; auto=a;
            if (!m.equals("auto") && !m.equals("lan") && !m.equals("relay")) throw new IllegalArgumentException();
            if ((m.equals("lan") && lan.isEmpty()) || (m.equals("relay") && relay.isEmpty()) ||
                (m.equals("auto") && lan.isEmpty() && relay.isEmpty())) throw new IllegalArgumentException();
            if (!relay.isEmpty() && !lan.isEmpty() && URI.create(relay).getHost().equals(URI.create(lan).getHost()))
                throw new IllegalArgumentException();
        }
        boolean same(Profile p) {return p!=null && mode.equals(p.mode) && lan.equals(p.lan) && relay.equals(p.relay);}
        static String full(String s) {return s.isEmpty()?"":s+"/mirror";}
        JSONObject json() {
            return jsonObject("lan",full(lan),"relay",full(relay),"mode",mode,"auto",auto);
        }
        boolean http(){
            return (!mode.equals("lan") && relay.startsWith("http:")) ||
                (!mode.equals("relay") && (lan.isEmpty() || lan.startsWith("http:")));
        }
    }

    static JSONObject jsonObject(Object... fields) {
        JSONObject obj=new JSONObject();
        try {
            for(int i=0;i<fields.length;i+=2) obj.put((String)fields[i],fields[i+1]);
        } catch(Exception bad){throw new IllegalArgumentException(bad);}
        return obj;
    }

    static final class Result {
        String lan="skipped",relay="skipped",network="网络不可用",local="";
        long lanMs, relayMs;
        boolean hasLan(){return "ok".equals(lan);}
        boolean hasRelay(){return "ok".equals(relay);}
        String best(){return hasLan()?"lan":hasRelay()?"relay":"";}
        JSONObject json(){
            return jsonObject("lan",lan,"relay",relay,"route",best(),"network",network,
                "time",hasLan()?lanMs:hasRelay()?relayMs:0);
        }
    }

    private final Network network;
    private final LinkProperties links;
    private final boolean localTransport;
    private final Result result=new Result();

    NetworkCheck(ConnectivityManager manager){
        network=manager.getActiveNetwork();
        NetworkCapabilities cap=network==null?null:manager.getNetworkCapabilities(network);
        links=network==null?null:manager.getLinkProperties(network);
        boolean wifi=cap!=null && cap.hasTransport(NetworkCapabilities.TRANSPORT_WIFI);
        boolean wired=cap!=null && cap.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET);
        boolean vpn=cap!=null && cap.hasTransport(NetworkCapabilities.TRANSPORT_VPN);
        localTransport=(wifi||wired) && !vpn;
        if(cap!=null)result.network=vpn?"VPN":wifi?"Wi-Fi":wired?"以太网":
            cap.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)?"移动网络":"当前网络";
    }

    private boolean onLink(String address) {
        if(address.isEmpty() || links==null) return false;
        String host=URI.create(address).getHost();
        if(host.endsWith(".local")) return true;
        for(LinkAddress a:links.getLinkAddresses()){
            if(a.getAddress() instanceof Inet4Address && Routes.matches(host,a.getAddress().getHostAddress(),a.getPrefixLength()))
                return true;
        }
        return false;
    }

    // Only probe a configured origin or a single Gate-provided candidate on the current subnet.
    // There is no enumeration of neighboring hosts or ports.
    Result run(Profile p,String ip,boolean testBoth){
        if (!p.mode.equals("relay")) {
            result.lan=!localTransport?"cell":p.lan.isEmpty()?"auto":"outside";
            LinkedHashSet<String> options=new LinkedHashSet<>();
            if(p.mode.equals("auto"))options.add(Routes.candidate(p.lan,ip));
            options.add(p.lan);
            for(String address:options) {
                if(address.isEmpty() || !Routes.wantLAN(p.mode,localTransport,onLink(address),address.equals(p.lan))) continue;
                if(!p.relay.isEmpty() && URI.create(address).getHost().equals(URI.create(p.relay).getHost()))continue;
                long start=SystemClock.elapsedRealtime();
                if(Routes.check(address,onLink(address)?1050:720)){
                    result.lan="ok"; result.local=address;
                    result.lanMs=SystemClock.elapsedRealtime()-start;
                    break;
                }
                result.lan="unreachable";
            }
        }
        if(!p.mode.equals("lan") && (!result.hasLan()||testBoth)){
            long start=SystemClock.elapsedRealtime();
            result.relay=p.relay.isEmpty()?"empty":network!=null&&Routes.check(p.relay,3200)?"ok":"unreachable";
            result.relayMs=SystemClock.elapsedRealtime()-start;
        }
        return result;
    }
}
