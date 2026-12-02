package esp

// paintshopAdminTmpl is the admin page (ModulePages, paintshop_mod.go). It must never contain a
// backtick.
const paintshopAdminTmpl = `{{define "content"}}
<h2>Paintshop</h2>
<p style="margin-bottom:12px;font-size:13px;color:#9ca3af;max-width:960px">
  The station service CCP cut, restored by the GM-Paintshop module. Pilots docked at a station whose
  operation offers the Paintshop service (bit 131072) give their ship a faction livery and recolour it
  with the client's 15 paints. Everyone in space sees the result. Each change is charged per slot to the
  station owner (journal "Paintshop Fee"); going back to stock is free. Paint stays with the ship
  (trades included) and is lost when it is destroyed or repackaged.
</p>

{{if .Msg}}<div class="alert alert-success">{{.Msg}}</div>{{end}}
{{if not .Ready}}
<div class="alert" style="background:#3b2020;color:#fca5a5">The game server's Paintshop is not running (not started, or its boot failed: see the server log). Clear is unavailable.</div>
{{end}}
{{if not .Enabled}}
<div class="alert" style="background:#3b2f20;color:#fcd34d">The Paintshop is switched off: pilots see no paint and the service refuses.</div>
{{end}}

<div class="stats">
  <div class="stat"><div class="label">Painted ships</div><div class="value">{{len .Jobs}}</div></div>
  <div class="stat"><div class="label">Stations with a Paintshop</div><div class="value">{{if ge .Flagged 0}}{{commas .Flagged}} / {{commas .Stations}}{{else}}—{{end}}</div></div>
</div>

<div class="card">
  <h3>Settings</h3>
  <form method="post" action="/paintshop">
    <input type="hidden" name="action" value="settings">
    <p><label><input type="checkbox" name="enabled" value="1" {{if .Enabled}}checked{{end}}> Paintshop open</label></p>
    <table>
      <tr><td>Livery fee (ISK)</td><td><input name="feeLivery" value="{{printf "%.0f" .FeeLivery}}"></td></tr>
      <tr><td>Primary paint fee (ISK)</td><td><input name="feePrimary" value="{{printf "%.0f" .FeePrimary}}"></td></tr>
      <tr><td>Secondary paint fee (ISK)</td><td><input name="feeSecondary" value="{{printf "%.0f" .FeeSecondary}}"></td></tr>
      <tr><td>Emblem fee (ISK)</td><td><input name="feeEmblem" value="{{printf "%.0f" .FeeEmblem}}"></td></tr>
    </table>
    <p style="margin-top:8px"><button type="submit">Save</button></p>
  </form>
  <p style="font-size:12px;color:#9ca3af;margin-top:8px">
    0 makes a slot free. Which stations offer the service is set by station operation, like every other
    service (<a href="/stations">Stations</a>). server_settings <code>clientPatches.paintshop = 0</code>
    stops sending the client UI to pilots who log in afterwards.
  </p>
</div>

<div class="card">
  <h3>Paint jobs</h3>
  {{if .Jobs}}
  <table>
    <tr><th>Ship</th><th>Type</th><th>Owner</th><th>Livery</th><th>Paint</th><th>Emblem</th><th>Paid</th><th>Updated (UTC)</th><th></th></tr>
    {{range .Jobs}}
    <tr>
      <td>{{if .ShipName}}{{.ShipName}}{{else}}—{{end}} <span style="color:#6b7280">#{{.ItemID}}</span></td>
      <td>{{.TypeName}}</td>
      <td>{{if .OwnerName}}{{.OwnerName}}{{else}}#{{.OwnerID}}{{end}}</td>
      <td style="font-size:12px">{{if .LiveryKey}}{{.LiveryKey}}{{else}}stock{{end}}</td>
      <td>{{.PrimaryID}} / {{.SecondaryID}}</td>
      <td style="font-size:12px">{{if .HasEmblem}}{{.EmblemShape}} / {{.EmblemColor}}{{else}}—{{end}}</td>
      <td>{{formatISK .PaidISK}}</td>
      <td>{{.When}}</td>
      <td>
        <form method="post" action="/paintshop" style="display:inline" onsubmit="return confirm('Put this ship back to stock? Nothing is refunded.')">
          <input type="hidden" name="action" value="clear"><input type="hidden" name="itemID" value="{{.ItemID}}">
          <button type="submit">Clear</button>
        </form>
      </td>
    </tr>
    {{end}}
  </table>
  {{else}}
  <p style="color:#9ca3af">No ship has been painted yet.</p>
  {{end}}
</div>
{{end}}`
