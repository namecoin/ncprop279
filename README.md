# Tor Prop279 Provider for Namecoin

`ncprop279` acts as a bridge between Tor Prop279 clients and Namecoin; it can be used for Namecoin naming in Tor.  Unlike `dns-prop279`, it does not use the DNS wire protocol.  This reduces attack surface and binary size, but prevents delegation from Namecoin to DNS via NS/DS records.

## Usage

You need [StemNS](https://github.com/namecoin/StemNS) or [TorNS](https://github.com/meejah/TorNS) in order to use `ncprop279`.  You also need a Namecoin lookup client such as Namecoin Core, ConsensusJ-Namecoin, or Electrum-NMC.  Your StemNS/TorNS services configuration might look like this:

```
_service_to_command = {
    "bit.onion": ['/path/to/ncprop279'],
    "bit": ['/path/to/ncprop279'],
}
```

ncprop279 can be configured by arguments on the command line (see `ncprop279 -help`)
or by the same arguments listed in a configuration file. An example configuration
file is provided in `ncprop279.conf` in this repository, uncomment and edit any
desired lines. Note that the `[ncprop279]` section header is required. This configuration
file will not be used automatically. To specify command line arguments directly
or give a path to the configuration file, append to the list in the map
mentioned above:

    "bit.onion": ['/path/to/ncprop279', '-conf=/path/to/ncprop279.conf']

For I2P-only resolution, use `-ncprop279.onlyi2p=true`. For an I2P exit
that should prefer I2P but allow onion or IP fallback, use
`-ncprop279.i2pexit=true` instead. These boolean options require an explicit
value, and `onlyi2p`, `onlyonion`, and `i2pexit` are mutually exclusive.

## TLS Notes

Prop279 returns an address; it does not perform a TLS handshake, validate a
certificate, or pass TLSA records to the application. ncprop279 makes an
auxiliary TLSA query for the original .bit hostname so that ncdns's supported
certificate-store hooks also run when an `_i2p` or `_tor` lookup succeeds
without an A/AAAA lookup. Other DANE/TLSA forms, including public-key-only
pins, require TLSA-aware Namecoin TLS support in the client.

The original .bit name still needs an applicable TLS record. In particular, a
TLS record under a wildcard subdomain does not cover the zone apex.

Keep the original .bit hostname in the URL, HTTP `Host`, and TLS SNI. An I2P
`.b32.i2p` address is a routing destination, not a replacement hostname for
certificate validation. A certificate valid only for `example.bit` does not
match an `example.b32.i2p` URL.

## Security Notes

* `ncprop279` hasn't been carefully checked for proxy leaks.
* Using `ncprop279` will make you stand out from other Tor users.
* Stream isolation for streams opened by applications (e.g. Tor Browser) should work fine.
* Stream isolation metadata is passed through to the Namecoin lookup client, so any network traffic produced as a result of your lookups (e.g. traffic between Electrum-NMC and ElectrumX) will be stream-isolated.
* Lookups are cached; the cache is stream-isolated.
* This whole thing is highly experimental!  Please test it and give feedback, but **don't rely on it behaving correctly**.

## License

ncprop279 is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

ncprop279 is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
GNU General Public License for more details.

You should have received a copy of the GNU General Public License
along with ncprop279.  If not, see [https://www.gnu.org/licenses/](https://www.gnu.org/licenses/).

ncprop279 is produced independently from the Tor® anonymity software and carries no guarantee from The Tor Project about quality, suitability or anything else.
