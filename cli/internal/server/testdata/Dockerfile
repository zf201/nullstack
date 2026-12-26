# A server like a hosting account: an ordinary user with ssh, a web folder where only
# .htaccess counts, PHP, and no root. Only for tests, which build and remove it.
FROM debian:trixie-slim
RUN apt-get update \
  && apt-get install -y --no-install-recommends openssh-server apache2 libapache2-mod-php ssl-cert \
       curl procps postgresql-client \
  && rm -rf /var/lib/apt/lists/* /etc/ssh/ssh_host_* \
  && useradd --create-home --shell /bin/bash site \
  && chmod 711 /home/site \
  && install -d -o site -g site /home/site/public_html \
  && install -d -o site -g site -m 700 /home/site/.ssh \
  && mkdir -p /run/sshd \
  && a2enmod -q rewrite proxy proxy_http headers ssl \
  && sed -i 's/=www-data/=site/' /etc/apache2/envvars \
  && rm /etc/apache2/sites-enabled/*
COPY apache.conf /etc/apache2/sites-enabled/site.conf
# Everything that the keys of null must not get is allowed here.
RUN printf '%s\n' 'AllowTcpForwarding yes' 'AllowAgentForwarding yes' 'AllowStreamLocalForwarding yes' \
      'PermitTTY yes' 'PasswordAuthentication no' 'MaxStartups 100' > /etc/ssh/sshd_config.d/test.conf
CMD ["sh", "-c", "ssh-keygen -A && /usr/sbin/sshd && exec apache2ctl -D FOREGROUND"]
