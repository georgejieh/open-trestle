FROM scratch
COPY .container/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY .container/yu /usr/local/bin/yu
COPY .container/wenming /usr/local/bin/wenming
COPY --chown=0:0 --chmod=0555 .container/libexec/da-yu/da-yu-scan-helper /usr/local/libexec/da-yu/da-yu-scan-helper
COPY .container/LICENSE /licenses/da-yu/LICENSE
COPY .container/NOTICE /licenses/da-yu/NOTICE
COPY .container/licenses /licenses/da-yu/third-party
COPY .container/release /licenses/da-yu/release
COPY --chown=65532:65532 .container/data /var/lib/da-yu
USER 65532:65532
WORKDIR /var/lib/da-yu
# The secret scanner keeps its private compile cache here. Mount a writable
# volume at /var/lib/da-yu.
ENV XDG_CACHE_HOME=/var/lib/da-yu/cache
# wenming listens on 127.0.0.1:8741 by default, reachable only inside the
# container. Publishing the port needs --listen 0.0.0.0:8741 with --tls-cert and
# --tls-key (a non-loopback address requires TLS); local review mode
# (--local-full-review) requires a loopback address.
EXPOSE 8741
ENTRYPOINT ["/usr/local/bin/wenming"]
