using System.Diagnostics;
using System.Net;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.Text.Json;
using System.Text.RegularExpressions;

internal sealed record Profile(string lan, string relay, string mode="auto", bool auto=true) {
    public Profile Validate() {
        var a=Wire.Parse(lan,true);var b=Wire.Parse(relay,false);
        if (mode is not ("auto" or "lan" or "relay") || (a==""&&mode=="lan") || (b==""&&mode=="relay") ||
            a=="" && b=="" || a!="" && b!="" && new Uri(a).Host==new Uri(b).Host)throw new FormatException();
        return this with {lan=a,relay=b};
    }
    public Profile Display()=>this with { lan=lan==""?"":lan+"/mirror",relay=relay==""?"":relay+"/mirror" };
    public bool UsesHttp=>mode!="lan" && relay.StartsWith("http:") || mode!="relay" && (lan=="" || lan.StartsWith("http:"));
}
internal sealed class Choice {
    string current="",pending="";
    int observations;
    public string Next(string best) {
        if (current==best) {observations=0;return current;}
        if (pending!=best) {pending=best;observations=0;}
        if (++observations>=2 || current=="") {current=best;observations=0;}
        return current;
    }
}

internal static class Wire {
    static readonly HttpClient Client=new(new SocketsHttpHandler {
        UseCookies=false,UseProxy=false,AllowAutoRedirect=false,PooledConnectionLifetime=TimeSpan.FromSeconds(15)
    }) { MaxResponseContentBufferSize=32768 };
    static bool Numeric(string host)=>Regex.IsMatch(host,@"^\d+\.\d+\.\d+\.\d+$");
    static bool Local(string host) {
        if(!Numeric(host)||!IPAddress.TryParse(host,out var addr))return false;
        var b=addr.GetAddressBytes();
        return b[0]==10 || b[0]==192 && b[1]==168 || b[0]==172 && b[1] is >=16 and <=31;
    }
    public static string Parse(string raw,bool lan) {
        raw=raw.Trim();
        if (raw=="") return "";
        if (!raw.Contains("://")) {
            bool tls=Regex.IsMatch(raw,@"^[^/]+:443(/.*)?") || !lan && !Regex.IsMatch(raw,@"^[0-9.]+(:[0-9]+)?(/.*)?$");
            raw=(tls?"https://":"http://")+raw;
        }
        var m=Regex.Match(raw,@"^https?://([a-z0-9.-]+)(?::(\d{1,5}))?(?:/|/(mirror|login|gate)/?)?$",RegexOptions.IgnoreCase);
        if(!m.Success||!Uri.TryCreate(raw,UriKind.Absolute,out var u)||u.Port<=0 || u.IsLoopback || !u.Host.Contains('.') ||
           !u.Host.Equals(m.Groups[1].Value,StringComparison.OrdinalIgnoreCase))throw new FormatException();
        if(u.HostNameType==UriHostNameType.IPv4) {
            var b=IPAddress.Parse(u.Host).GetAddressBytes();
            if(!Numeric(u.Host)||b[0]==0||b[0]>=224||b[0]==169&&b[1]==254)throw new FormatException();
        }
        if(lan && !Local(u.Host) && !u.Host.EndsWith(".local",StringComparison.Ordinal))throw new FormatException();
        return u.GetLeftPart(UriPartial.Authority);
    }
    public static bool Same(string origin,string? url)=>origin!="" && Uri.TryCreate(url,UriKind.Absolute,out var u) &&
        (u.Scheme=="https"||u.Scheme=="http") && u.UserInfo=="" && u.GetLeftPart(UriPartial.Authority)==origin;
    public static string Learned(string local,string ip) {
        if (!Local(ip))return "";
        var u=new Uri(local==""?"http://192.168.1.1:15000":local);
        if(!Numeric(u.Host))return "";
        try{return Parse(u.Scheme+"://"+ip+":"+u.Port,true);}catch(FormatException){return "";}
    }
    public static bool Candidate(string remote,string local,int prefix) {
        if (prefix<=0||prefix>32 || !Local(remote) || !Local(local))return false;
        var r=IPAddress.Parse(remote).GetAddressBytes();var l=IPAddress.Parse(local).GetAddressBytes();
        for(int i=0;i<4&&prefix>0;i++,prefix-=8) {
            int shift=Math.Max(0,8-prefix);
            if((r[i]>>shift)!=(l[i]>>shift))return false;
        }
        return true;
    }
    static async Task<string> Read(string url,string type,CancellationToken ct) {
        using var msg=new HttpRequestMessage(HttpMethod.Get,url);
        msg.Headers.Add("Accept",type);
        using var response=await Client.SendAsync(msg,ct);
        if(response.StatusCode!=HttpStatusCode.OK || response.Content.Headers.ContentType?.MediaType!=type)return "";
        return await response.Content.ReadAsStringAsync(ct);
    }
    public static async Task<bool> Check(string address,int timeout) {
        if(address=="")return false;
        using var cts=new CancellationTokenSource(timeout);
        try{
            using var status=JsonDocument.Parse(await Read(address+"/api/access-status?client=probe","application/json",cts.Token));
            if(!status.RootElement.GetProperty("ok").GetBoolean())return false;
            if(status.RootElement.TryGetProperty("gate",out var gate))return gate.GetInt32()==1;
            using var login=JsonDocument.Parse(await Read(address+"/api/auth/challenge?status=1","application/json",cts.Token));
            return new[]{"captcha_enabled","captcha_required","setup_required"}.All(key=>
                login.RootElement.GetProperty(key).ValueKind is JsonValueKind.False or JsonValueKind.True);
        }catch(Exception){return false;}
    }
    public sealed record Result(string lan,string relay,string route,string network,long time,string address);
    public static async Task<Result> Probe(Profile p,string hint,bool both) {
        var interfaces=NetworkInterface.GetAllNetworkInterfaces().Where(n=>n.OperationalStatus==OperationalStatus.Up &&
            n.NetworkInterfaceType is NetworkInterfaceType.Wireless80211 or NetworkInterfaceType.Ethernet).ToArray();
        string net=interfaces.Any(n=>n.NetworkInterfaceType==NetworkInterfaceType.Wireless80211)?"Wi-Fi":
            interfaces.Length>0?"以太网":"当前网络";
        string address="",lan="skipped",relay="skipped";
        long ms=0;
        bool OnLink(string url)=>interfaces.Any(n=>n.GetIPProperties().UnicastAddresses.Any(a=>
            a.Address.AddressFamily==AddressFamily.InterNetwork&&Candidate(new Uri(url).Host,a.Address.ToString(),a.PrefixLength)));
        if (p.mode!="relay") {
            lan=p.lan==""?"auto":"unreachable";
            foreach(string url in new[]{p.mode=="auto"?Learned(p.lan,hint):"",p.lan}.Distinct()) {
                if(url=="" || url!=p.lan && !OnLink(url) || p.relay!="" && new Uri(url).Host==new Uri(p.relay).Host)continue;
                var watch=Stopwatch.StartNew();
                if(await Check(url,OnLink(url)?1700:960)) {
                    lan="ok";address=url;ms=watch.ElapsedMilliseconds;break;
                }
            }
        }
        if(p.mode!="lan" && (address==""||both)) {
            var watch=Stopwatch.StartNew();
            relay=p.relay==""?"empty":await Check(p.relay,5400)?"ok":"unreachable";
            if(address=="" && relay=="ok"){address=p.relay;ms=watch.ElapsedMilliseconds;}
        }
        return new Result(lan,relay,lan=="ok"?"lan":relay=="ok"?"relay":"",net,ms,address);
    }
}
